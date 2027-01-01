package ai.pebble.android.ui.chat
import android.content.Context; import android.graphics.BitmapFactory; import android.net.Uri; import android.provider.OpenableColumns; import androidx.activity.compose.rememberLauncherForActivityResult; import androidx.activity.result.PickVisualMediaRequest; import androidx.activity.result.contract.ActivityResultContracts; import androidx.compose.foundation.Image; import androidx.compose.foundation.background; import androidx.compose.foundation.border
import androidx.compose.animation.animateContentSize
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.snap
import androidx.compose.animation.core.tween
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.withStyle
import ai.pebble.android.data.BotTask
import ai.pebble.android.data.QueuedItem
import ai.pebble.android.ui.theme.LocalReduceMotion
import ai.pebble.android.ui.theme.scaledIconDp
import androidx.compose.foundation.horizontalScroll; import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.PaddingValues; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.Spacer; import androidx.compose.foundation.layout.WindowInsets; import androidx.compose.foundation.layout.fillMaxSize; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.height; import androidx.compose.foundation.layout.heightIn; import androidx.compose.foundation.layout.ime; import androidx.compose.foundation.layout.navigationBars; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.foundation.layout.union; import androidx.compose.foundation.layout.widthIn; import androidx.compose.foundation.layout.windowInsetsPadding; import androidx.compose.foundation.lazy.LazyColumn; import androidx.compose.foundation.lazy.itemsIndexed; import androidx.compose.foundation.lazy.rememberLazyListState; import androidx.compose.foundation.rememberScrollState; import androidx.compose.foundation.shape.CircleShape; import androidx.compose.foundation.shape.RoundedCornerShape; import androidx.compose.material3.Button; import androidx.compose.material3.ButtonDefaults; import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu; import androidx.compose.material3.DropdownMenuItem; import androidx.compose.material3.ExperimentalMaterial3Api; import androidx.compose.material3.HorizontalDivider; import androidx.compose.material3.Icon; import androidx.compose.material3.IconButton; import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton; import androidx.compose.material3.Surface; import androidx.compose.material3.Text; import androidx.compose.material3.TextButton; import androidx.compose.material3.TopAppBar; import androidx.compose.material3.TopAppBarDefaults; import androidx.compose.material3.rememberModalBottomSheetState; import androidx.compose.runtime.Composable; import androidx.compose.runtime.DisposableEffect; import androidx.compose.runtime.Immutable; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.derivedStateOf; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableStateListOf; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberCoroutineScope; import androidx.compose.runtime.rememberUpdatedState; import androidx.compose.runtime.setValue; import androidx.compose.runtime.snapshotFlow; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier; import androidx.compose.ui.draw.clip; import androidx.compose.ui.draw.drawBehind; import androidx.compose.ui.geometry.CornerRadius; import androidx.compose.ui.draw.shadow; import androidx.compose.ui.graphics.Color; import androidx.compose.ui.graphics.SolidColor; import androidx.compose.ui.graphics.asImageBitmap; import androidx.compose.ui.layout.ContentScale; import androidx.compose.ui.platform.LocalContext; import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.style.TextAlign; import androidx.compose.ui.text.style.TextOverflow; import androidx.compose.ui.unit.dp; import androidx.compose.ui.unit.sp; import ai.pebble.android.data.ChatMessage; import ai.pebble.android.data.MentionCandidate; import ai.pebble.android.data.MessageMedia; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.PendingAttachment; import ai.pebble.android.data.SlashCommandItem; import ai.pebble.android.data.errText; import ai.pebble.android.data.formatStamp; import ai.pebble.android.data.parseIsoInstant; import ai.pebble.android.ui.theme.BotAccent; import ai.pebble.android.ui.theme.BotAvatar; import ai.pebble.android.ui.theme.BotTagBadge; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.MonoFont; import ai.pebble.android.ui.theme.PebbleDimens; import ai.pebble.android.ui.theme.pebbleMoodFor; import ai.pebble.android.ui.theme.StatusTextBanner; import ai.pebble.android.ui.theme.TagPill; import kotlinx.coroutines.Dispatchers; import kotlinx.coroutines.Job; import kotlinx.coroutines.delay; import kotlinx.coroutines.launch; import kotlinx.coroutines.withContext; import java.time.Duration; import java.util.UUID; import androidx.compose.ui.res.painterResource; import ai.pebble.android.ui.theme.PebbleIcons
internal fun orderMessagesForDisplay(messages: List<ChatMessage>): List<ChatMessage> {
    if (messages.none { it.role == "agent_reply" }) return messages
    val n = messages.size
    val out = ArrayList<ChatMessage>(n)
    val prev = IntArray(n)
    val next = IntArray(n)
    var head = -1
    var tail = -1
    var moved = false
    fun hasEarlierSameTurn(startNode: Int, turn: Int, session: String): Boolean {
        var i = startNode
        while (i >= 0) {
            val m = out[i]
            if (m.role != "user" && m.role != "assistant" && m.role != "bot_out" && m.role != "bot_in") {
                return false
            }
            val ms = m.sessionId.orEmpty()
            if (session.isNotEmpty() && ms.isNotEmpty() && ms != session) return false
            val mt = m.turn ?: 0
            if (mt == turn && (session.isEmpty() || ms == session || m.role == "user")) return true
            if (m.role == "user" && (mt > turn || mt == 0)) {
                i = prev[i]
                continue
            }
            return false
        }
        return false
    }
    for (m in messages) {
        val cur = out.size
        out.add(m)
        if (m.role == "agent_reply") {
            val mTurn = m.turn ?: 0
            val mSession = m.sessionId.orEmpty()
            if (mTurn <= 0) {
                prev[cur] = tail
                next[cur] = -1
                if (tail >= 0) next[tail] = cur else head = cur
                tail = cur
                continue
            }
            var cursor = tail
            while (cursor >= 0) {
                val p = out[cursor]
                val prevTurn = p.turn ?: 0
                val prevSession = p.sessionId.orEmpty()
                if ((p.role == "assistant" || p.role == "bot_out" || p.role == "bot_in") && prevTurn == mTurn && prevSession == mSession) {
                    cursor = prev[cursor]
                    continue
                }
                if (p.role == "user" && (mSession.isEmpty() || prevSession.isEmpty() || prevSession == mSession)) {
                    if (p.steered == true) {
                        break
                    }
                    if (prevTurn > mTurn && (mSession.isEmpty() || prevSession == mSession)) {
                        cursor = prev[cursor]
                        continue
                    }
                    if ((prevTurn == mTurn || prevTurn == 0) && hasEarlierSameTurn(prev[cursor], mTurn, mSession)) {
                        cursor = prev[cursor]
                        continue
                    }
                }
                break
            }
            if (cursor == tail) {
                prev[cur] = tail
                next[cur] = -1
                if (tail >= 0) next[tail] = cur else head = cur
                tail = cur
            } else {
                moved = true
                if (cursor < 0) {
                    prev[cur] = -1
                    next[cur] = head
                    if (head >= 0) prev[head] = cur
                    head = cur
                } else {
                    val after = next[cursor]
                    prev[cur] = cursor
                    next[cur] = after
                    next[cursor] = cur
                    if (after >= 0) prev[after] = cur else tail = cur
                }
            }
        } else {
            prev[cur] = tail
            next[cur] = -1
            if (tail >= 0) next[tail] = cur else head = cur
            tail = cur
        }
    }
    if (!moved) return out
    val result = ArrayList<ChatMessage>(n)
    var c = head
    while (c >= 0) {
        result.add(out[c])
        c = next[c]
    }
    return result
}
internal fun shouldDisplayAgentReply(ordered: List<ChatMessage>, index: Int): Boolean {
    if (index !in ordered.indices) return false
    val m = ordered[index]
    if (m.role != "agent_reply") return false
    val hasTools = !m.tools.isNullOrEmpty()
    val hasText = m.body.isNotBlank()
    if (!hasTools && !hasText) return false
    val mTurn = m.turn ?: 0
    val mSession = m.sessionId.orEmpty()
    for (j in (index + 1) until ordered.size) {
        val next = ordered[j]
        if (next.role == "internal") continue
        if (next.role == "user") {
            if (next.steered == true) return true
            break
        }
        if (next.role == "assistant") {
            val nextTurn = next.turn ?: 0
            val nextSession = next.sessionId.orEmpty()
            val sameSession = mSession.isEmpty() || nextSession.isEmpty() || mSession == nextSession
            val sameTurn = mTurn <= 0 || nextTurn <= 0 || mTurn == nextTurn
            if (sameSession && sameTurn) return false
            break
        }
        if (next.role == "system" || next.role == "context_rotation") break
    }
    return true
}
internal fun findLiveTurnInsertIndex(entries: List<TimelineEntry>, sessionId: String?, turn: Int?, queuedCount: Int = 0, liveStartedAtMs: Long = 0L, afterMessageId: String? = null, deterministicAnchor: Boolean = false): Int {
    if (entries.isEmpty()) return 0; val targetSession = sessionId.orEmpty(); val hasTurn = turn != null && turn > 0; var remainingQueued = queuedCount.coerceAtLeast(0)
    val targetAfterId = afterMessageId?.trim().orEmpty()
    var afterBoundaryIdx = -1
    if (targetAfterId.isNotEmpty()) {
        for (i in entries.lastIndex downTo 0) {
            when (val e = entries[i]) {
                is TimelineEntry.Message -> if (e.msg.id == targetAfterId) { afterBoundaryIdx = i; break }
                is TimelineEntry.Collab -> if (e.items.any { it.id == targetAfterId }) { afterBoundaryIdx = i; break }
            }
        }
    }
    if (deterministicAnchor && targetAfterId.isNotEmpty()) {
        // New protocol (chat.live_turn_anchor): anchor directly after afterMessageId when present,
        // or safely fall back to tail if afterMessageId slid out of the 200-message window.
        return if (afterBoundaryIdx >= 0) afterBoundaryIdx + 1 else entries.size
    }
    if (!hasTurn && remainingQueued == 0 && liveStartedAtMs <= 0L && afterBoundaryIdx < 0) return entries.size; fun sameSessionStrict(msg: ChatMessage): Boolean = targetSession.isEmpty() || msg.sessionId.orEmpty() == targetSession
fun sameSession(msg: ChatMessage): Boolean = targetSession.isEmpty() || msg.sessionId.isNullOrEmpty() || msg.sessionId == targetSession
    fun isAfterLiveStart(msg: ChatMessage): Boolean { if (deterministicAnchor || liveStartedAtMs <= 0L) return false; val inst = parseIsoInstant(msg.createdAt) ?: return false; return inst.toEpochMilli() - liveStartedAtMs > 100L }
    fun isAtOrBeforeLiveStart(msg: ChatMessage): Boolean { if (afterBoundaryIdx >= 0 || deterministicAnchor) return false; if (liveStartedAtMs <= 0L) return false; val inst = parseIsoInstant(msg.createdAt) ?: return false; return inst.toEpochMilli() <= liveStartedAtMs }
    fun hasEarlierCurrentTurnEntry(beforeExclusive: Int): Boolean { for (i in (beforeExclusive - 1) downTo 0) { if (afterBoundaryIdx >= 0 && i <= afterBoundaryIdx) return true; when (val prev = entries[i]) { is TimelineEntry.Collab -> { val first = prev.items.firstOrNull() ?: continue; return hasTurn && sameSessionStrict(first) && (first.turn ?: 0) == turn }; is TimelineEntry.Message -> { val m = prev.msg; if (m.role != "user" && m.role != "assistant" && m.role != "stage" && m.role != "card") { return false }; if (!sameSession(m)) return false; if (!hasTurn) { return m.role == "user" }; val mTurn = m.turn ?: 0; if (mTurn == turn) return true; if (m.role == "user" && (mTurn > turn!! || mTurn == 0)) continue; return false } } }; return false }
    var idx = entries.size
    while (idx > 0) {
        if (afterBoundaryIdx >= 0 && idx - 1 <= afterBoundaryIdx) break
        when (val prevEntry = entries[idx - 1]) { is TimelineEntry.Collab -> { val first = prevEntry.items.firstOrNull(); if (hasTurn && first != null && sameSessionStrict(first) && (first.turn ?: 0) == turn && !isAtOrBeforeLiveStart(first)) { idx -= 1; continue }; break }; is TimelineEntry.Message -> { val msg = prevEntry.msg; val msgTurn = msg.turn ?: 0; when (msg.role) { "assistant", "stage", "card" -> { if (hasTurn && msgTurn == turn && sameSessionStrict(msg) && !isAtOrBeforeLiveStart(msg)) { idx -= 1 } else { break } }; "user" -> { if (msg.steered == true) { break }; val strictlyFutureTurn = hasTurn && msgTurn > turn!! && sameSessionStrict(msg); val matchesTurnOrNewer = !hasTurn || msgTurn == 0 || msgTurn >= turn!!; val queuedByTime = sameSession(msg) && matchesTurnOrNewer && isAfterLiveStart(msg); val queuedByCount = remainingQueued > 0 && sameSession(msg) && matchesTurnOrNewer && hasEarlierCurrentTurnEntry(idx - 1); if (strictlyFutureTurn || queuedByTime || queuedByCount) { idx -= 1; if (remainingQueued > 0) remainingQueued -= 1 } else { break } } else -> break } } }
    }
    return idx
}
@Immutable internal sealed interface TimelineEntry {
    val id: String
    val createdAt: String?
    val showStamp: Boolean; val stampText: String; val switchedSide: Boolean
    @Immutable data class Message(val msg: ChatMessage, override val showStamp: Boolean = false, override val stampText: String = "", override val switchedSide: Boolean = false) : TimelineEntry {
        override val id: String
            get() = if (msg.role == "user" && !msg.clientMsgId.isNullOrBlank()) msg.clientMsgId else msg.id
        override val createdAt: String? get() = msg.createdAt
    }
    @Immutable data class Collab(override val id: String, val peerId: String, val items: List<ChatMessage>, override val createdAt: String?, override val showStamp: Boolean = false, override val stampText: String = "", override val switchedSide: Boolean = false) : TimelineEntry
}
private fun timelineMessageSide(msg: ChatMessage): TimelineSide = when (msg.role) {
    "user", "bot_out" -> TimelineSide.USER
    "assistant", "agent_reply", "bot_in", "stage", "card" -> TimelineSide.BOT
    else -> if (msg.from == "command") TimelineSide.BOT else TimelineSide.NEUTRAL
}
private fun isOver300Seconds(prev: java.time.Instant, cur: java.time.Instant): Boolean {
    var secs = cur.epochSecond - prev.epochSecond
    if (secs > 0L && cur.nano < prev.nano) secs -= 1L
    else if (secs < 0L && cur.nano > prev.nano) secs += 1L
    return secs > 300L
}
internal enum class CollabGroupStatus {
    RUNNING,
    COMPLETED,
    FAILED,
}

private val ACTIVE_COLLAB_TASK_STATUSES: Set<String> = setOf(
    "queued",
    "running",
    "waiting",
    "paused_quota",
    "paused_offline",
    "waiting_approval",
    "waiting_question",
    "waiting_secret",
    "waiting_takeover",
    "waiting_confirm",
)

private fun isCollabRegexWs(c: Char): Boolean =
    c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\u000B' || c == '\u000C'

private fun isCollabFenceLangChar(c: Char): Boolean =
    c in 'a'..'z' || c in 'A'..'Z' || c in '0'..'9' || c == '_' || c == '+' || c == '.' || c == '-'

private fun isCollabInlineStripChar(c: Char): Boolean =
    c == '#' || c == '>' || c == '*' || c == '`' || c == '_' || c == '~' || c == '[' || c == ']'

/**
 * Matches the URL/target portion of `![alt](...)` or `[label](...)` starting at `openParenIdx` (`'('`).
 * Exact equivalent of `\((?:<[^>\n]+>|[^)\s]+(?:\s+"[^"]*")?)\)`.
 * Returns the exclusive end index after `')'`, or `-1` if it does not match.
 */
private fun matchCollabMdTargetEnd(s: String, openParenIdx: Int, limit: Int): Int {
    var p = openParenIdx + 1
    if (p >= limit) return -1
    if (s[p] == '<') {
        p += 1
        val contentStart = p
        while (p < limit && s[p] != '>' && s[p] != '\n') p += 1
        if (p == contentStart || p >= limit || s[p] != '>') return -1
        return if (p + 1 < limit && s[p + 1] == ')') p + 2 else -1
    }
    val urlStart = p
    while (p < limit && s[p] != ')' && !isCollabRegexWs(s[p])) p += 1
    if (p == urlStart || p >= limit) return -1
    if (s[p] == ')') return p + 1
    if (!isCollabRegexWs(s[p])) return -1
    while (p < limit && isCollabRegexWs(s[p])) p += 1
    if (p >= limit || s[p] != '"') return -1
    p += 1
    while (p < limit && s[p] != '"') p += 1
    if (p >= limit) return -1
    return if (p + 1 < limit && s[p + 1] == ')') p + 2 else -1
}

private fun appendCleanedCollabRange(
    s: String,
    start: Int,
    end: Int,
    sb: StringBuilder,
    pendingSpace: Boolean,
): Boolean {
    var space = pendingSpace
    var i = start
    while (i < end) {
        val c = s[i]
        if (c == '`' && i + 2 < end && s[i + 1] == '`' && s[i + 2] == '`') {
            i += 3
            while (i < end && isCollabFenceLangChar(s[i])) i += 1
            space = true
            continue
        }
        if (isCollabInlineStripChar(c)) {
            i += 1
            continue
        }
        if (isCollabRegexWs(c)) {
            space = true
            i += 1
            continue
        }
        if (space && sb.isNotEmpty()) {
            sb.append(' ')
        }
        space = false
        sb.append(c)
        i += 1
    }
    return space
}

/**
 * Single-pass zero-regex equivalent of `COLLAB_MD_IMAGE_REGEX.replace(s, "$1")`.
 * Returns `s` unchanged (zero allocation) if no valid `![alt](target)` image span is matched.
 */
private fun stripCollabMdImages(s: String): String {
    val n = s.length
    var i = s.indexOf("![")
    if (i < 0) return s
    var sb: StringBuilder? = null
    var lastCopied = 0
    while (i >= 0 && i + 2 < n) {
        val closeB = s.indexOf(']', i + 2)
        if (closeB >= 0 && closeB + 1 < n && s[closeB + 1] == '(') {
            val targetEnd = matchCollabMdTargetEnd(s, closeB + 1, n)
            if (targetEnd >= 0) {
                val out = sb ?: StringBuilder(n).also { sb = it }
                if (i > lastCopied) out.append(s, lastCopied, i)
                if (closeB > i + 2) out.append(s, i + 2, closeB)
                lastCopied = targetEnd
                i = s.indexOf("![", targetEnd)
                continue
            }
        }
        i = s.indexOf("![", i + 2)
    }
    val out = sb ?: return s
    if (lastCopied < n) out.append(s, lastCopied, n)
    return out.toString()
}

/**
 * Single-pass zero-regex cleaner equivalent to the 5-pass collab markdown summary pipeline:
 * images `![alt](url) -> alt`, links `[label](url) -> label`, code fences ` ```lang -> ' '`,
 * inline markers `[#>*`_~[]] -> ''`, and whitespace collapsing/trimming.
 *
 * When `"!["` is present, images are stripped first (matching the exact pass order of the
 * original regex chain) so nested image-in-link cases like `[![alt](img)](url)` stay
 * 100% character-for-character identical.
 */
internal fun cleanCollabSummaryText(stripped: String): String {
    val src = if (stripped.indexOf("![") >= 0) stripCollabMdImages(stripped) else stripped
    val n = src.length
    if (n == 0) return ""
    val sb = StringBuilder(minOf(n, 256))
    var space = false
    var i = 0
    while (i < n) {
        val c = src[i]
        if (c == '[') {
            val closeB = src.indexOf(']', i + 1)
            if (closeB > i + 1 && closeB + 1 < n && src[closeB + 1] == '(') {
                val targetEnd = matchCollabMdTargetEnd(src, closeB + 1, n)
                if (targetEnd >= 0) {
                    space = appendCleanedCollabRange(src, i + 1, closeB, sb, space)
                    i = targetEnd
                    continue
                }
            }
        }
        if (c == '`' && i + 2 < n && src[i + 1] == '`' && src[i + 2] == '`') {
            i += 3
            while (i < n && isCollabFenceLangChar(src[i])) i += 1
            space = true
            continue
        }
        if (isCollabInlineStripChar(c)) {
            i += 1
            continue
        }
        if (isCollabRegexWs(c)) {
            space = true
            i += 1
            continue
        }
        if (space && sb.isNotEmpty()) {
            sb.append(' ')
        }
        space = false
        sb.append(c)
        i += 1
    }
    return sb.toString()
}

internal fun isFoldableCollabMessage(msg: ChatMessage): Boolean =
    (msg.role == "bot_out" || msg.role == "bot_in") && msg.card == null

internal fun stripCollabWrapperHeader(raw: String): String {
    var s = raw.trim()
    while (s.startsWith("[")) {
        val closeBracket = s.indexOf(']')
        if (closeBracket < 0) break
        val nl = s.indexOf('\n')
        if (nl in 0 until closeBracket) break
        val header = s.substring(0, closeBracket + 1)
        val isCollabHeader =
            header.startsWith("[Message from bot:") ||
                header.startsWith("[Async reply from bot:") ||
                header.startsWith("[User-facing handoff from bot:")
        if (!isCollabHeader) break
        s = s.substring(closeBracket + 1).trim()
    }
    return s
}

internal fun summarizeCollabGroup(items: List<ChatMessage>, fallback: String): String {
    for (item in items) {
        val raw = item.text ?: continue
        val stripped = stripCollabWrapperHeader(raw)
        if (stripped.isEmpty()) continue
        val cleaned = cleanCollabSummaryText(stripped)
        if (cleaned.isNotEmpty()) return cleaned
    }
    return fallback
}

internal fun formatCollabParticipantsLabel(
    firstItem: ChatMessage?,
    activeBotName: String,
    peerName: String,
): String {
    val firstIsOut = firstItem?.role != "bot_in"
    val firstSenderName = if (firstIsOut) activeBotName else peerName
    val firstTargetName = if (firstIsOut) peerName else activeBotName
    return "$firstSenderName ↔ $firstTargetName"
}

internal fun resolveCollabGroupStatus(
    items: List<ChatMessage>,
    activeBotId: String,
    peerId: String,
    tasksMap: Map<String, List<BotTask>>,
    peerQueuedItems: List<QueuedItem> = emptyList(),
    isLastGroupForPeer: Boolean = true,
): CollabGroupStatus = resolveCollabGroupStatus(
    items = items,
    activeBotId = activeBotId,
    peerId = peerId,
    activeTasks = tasksMap[activeBotId].orEmpty(),
    peerTasks = if (peerId.isNotEmpty() && peerId != activeBotId) tasksMap[peerId].orEmpty() else emptyList(),
    peerQueuedItems = peerQueuedItems,
    isLastGroupForPeer = isLastGroupForPeer,
)

internal fun resolveCollabGroupStatus(
    items: List<ChatMessage>,
    activeBotId: String,
    peerId: String,
    activeTasks: List<BotTask>,
    peerTasks: List<BotTask>,
    peerQueuedItems: List<QueuedItem> = emptyList(),
    isLastGroupForPeer: Boolean = true,
): CollabGroupStatus {
    if (items.isEmpty()) return CollabGroupStatus.COMPLETED

    // Step 1: collect unique non-blank taskIds (latest item first) and inspect active/peer tasks.
    if (activeTasks.isNotEmpty() || peerTasks.isNotEmpty()) {
        if (items.size == 1) {
            val tid = items[0].taskId?.trim().orEmpty()
            if (tid.isNotEmpty()) {
                val activeMatch = activeTasks.firstOrNull { it.id == tid }
                val peerMatch = peerTasks.firstOrNull { it.id == tid }
                if (activeMatch != null || peerMatch != null) {
                    val activeNorm = activeMatch?.status?.trim()?.lowercase()
                    val peerNorm = peerMatch?.status?.trim()?.lowercase()
                    if (activeNorm in ACTIVE_COLLAB_TASK_STATUSES || peerNorm in ACTIVE_COLLAB_TASK_STATUSES) {
                        return CollabGroupStatus.RUNNING
                    }
                    val statusNorm = activeNorm ?: peerNorm
                    return when (statusNorm) {
                        "failed", "cancelled" -> CollabGroupStatus.FAILED
                        "completed" -> CollabGroupStatus.COMPLETED
                        else -> CollabGroupStatus.COMPLETED
                    }
                }
            }
        } else {
            val taskIds = LinkedHashSet<String>(minOf(items.size, 8))
            for (i in items.lastIndex downTo 0) {
                val tid = items[i].taskId?.trim().orEmpty()
                if (tid.isNotEmpty()) taskIds.add(tid)
            }
            if (taskIds.isNotEmpty()) {
                var latestMatchedStatus: String? = null
                for (tid in taskIds) {
                    val activeMatch = activeTasks.firstOrNull { it.id == tid }
                    val peerMatch = peerTasks.firstOrNull { it.id == tid }
                    if (activeMatch == null && peerMatch == null) continue
                    val activeNorm = activeMatch?.status?.trim()?.lowercase()
                    val peerNorm = peerMatch?.status?.trim()?.lowercase()
                    if (activeNorm in ACTIVE_COLLAB_TASK_STATUSES || peerNorm in ACTIVE_COLLAB_TASK_STATUSES) {
                        return CollabGroupStatus.RUNNING
                    }
                    if (latestMatchedStatus == null) {
                        latestMatchedStatus = activeNorm ?: peerNorm
                    }
                }
                if (latestMatchedStatus != null) {
                    return when (latestMatchedStatus) {
                        "failed", "cancelled" -> CollabGroupStatus.FAILED
                        "completed" -> CollabGroupStatus.COMPLETED
                        else -> CollabGroupStatus.COMPLETED
                    }
                }
            }
        }
    }

    // Step 2: no taskId or historical fallback.
    val cleanActiveId = activeBotId.trim().removePrefix("bot:")
    val cleanPeerId = peerId.trim().removePrefix("bot:")
    if (isLastGroupForPeer && cleanActiveId.isNotEmpty() && cleanPeerId.isNotEmpty()) {
        val firstItemMs = items.firstNotNullOfOrNull { parseIsoInstant(it.createdAt)?.toEpochMilli() }
        fun hasMutualActiveTask(list: List<BotTask>, expectedReplyTo: String): Boolean {
            for (tk in list) {
                val norm = tk.status.trim().lowercase()
                if (norm !in ACTIVE_COLLAB_TASK_STATUSES) continue
                val replyTo = tk.replyToBotId?.trim()?.removePrefix("bot:").orEmpty()
                if (replyTo != expectedReplyTo) continue
                if (firstItemMs != null) {
                    val taskMs = parseIsoInstant(tk.createdAt)?.toEpochMilli() ?: continue
                    if (taskMs < firstItemMs - 5_000L) continue
                }
                return true
            }
            return false
        }
        if (hasMutualActiveTask(peerTasks, cleanActiveId) || hasMutualActiveTask(activeTasks, cleanPeerId)) {
            return CollabGroupStatus.RUNNING
        }
        val lastItem = items.lastOrNull()
        if (lastItem?.role == "bot_out" && peerQueuedItems.any { it.fromBotId?.trim()?.removePrefix("bot:") == cleanActiveId }) {
            return CollabGroupStatus.RUNNING
        }
    }

    val lastText = stripCollabWrapperHeader(items.lastOrNull()?.body.orEmpty()).trimStart()
    if (
        lastText.startsWith("Error:", ignoreCase = true) ||
        lastText.startsWith("Task failed", ignoreCase = true) ||
        lastText.startsWith("Task cancelled", ignoreCase = true)
    ) {
        return CollabGroupStatus.FAILED
    }
    return CollabGroupStatus.COMPLETED
}

internal fun buildTimelineEntries(
    messages: List<ChatMessage>,
    showContextStats: Boolean,
    hiddenStageTaskIds: Set<String> = emptySet(),
): List<TimelineEntry> {
    if (messages.isEmpty()) return emptyList()
    val ordered = orderMessagesForDisplay(messages)
    val hasAgentReply = ordered !== messages
    val hideAgentReply = if (hasAgentReply) {
        val hide = BooleanArray(ordered.size)
        var nextBarrier: ChatMessage? = null
        for (idx in ordered.indices.reversed()) {
            val m = ordered[idx]
            val role = m.role
            if (role == "agent_reply") {
                if (m.tools.isNullOrEmpty() && m.body.isBlank()) {
                    hide[idx] = true
                } else if (nextBarrier != null && nextBarrier.role == "assistant") {
                    val mSession = m.sessionId.orEmpty()
                    val nextSession = nextBarrier.sessionId.orEmpty()
                    val sameSession = mSession.isEmpty() || nextSession.isEmpty() || mSession == nextSession
                    val mTurn = m.turn ?: 0
                    val nextTurn = nextBarrier.turn ?: 0
                    val sameTurn = mTurn <= 0 || nextTurn <= 0 || mTurn == nextTurn
                    if (sameSession && sameTurn) hide[idx] = true
                }
            } else if (role == "user" || role == "assistant" || role == "system" || role == "context_rotation") {
                nextBarrier = m
            }
        }
        hide
    } else null
    val out = ArrayList<TimelineEntry>(ordered.size)
    var hasPrev = false
    var prevInstant: java.time.Instant? = null
    var prevSide = TimelineSide.NEUTRAL
    var pendingCollabId: String? = null
    var pendingCollabPeer: String? = null
    var pendingCollabCreatedAt: String? = null
    var pendingCollabItems: ArrayList<ChatMessage>? = null

    for (idx in ordered.indices) {
        val m = ordered[idx]
        if (m.role == "internal") continue
        if (m.role == "agent_reply" && (hideAgentReply == null || hideAgentReply[idx])) continue
        if (m.role == "stage" && hiddenStageTaskIds.isNotEmpty()) {
            val st = m.stage
            if (st != null && st.resolvedKind == ai.pebble.android.data.StageKind.TASK) {
                val tid = st.taskId?.trim().orEmpty()
                if (tid.isNotEmpty() && tid in hiddenStageTaskIds) continue
            }
        }
        if (isFoldableCollabMessage(m)) {
            val rawPeer = if (m.role == "bot_out") m.to.orEmpty() else m.from.orEmpty()
            val peerId = rawPeer.removePrefix("bot:")
            val curItems = pendingCollabItems
            if (curItems != null && pendingCollabPeer == peerId) {
                curItems.add(m)
            } else {
                if (curItems != null) {
                    val createdAt = pendingCollabCreatedAt
                    val curInstant = parseIsoInstant(createdAt)
                    val pInst = prevInstant
                    val showStamp = if (!hasPrev) true else if (curInstant != null && pInst != null) isOver300Seconds(pInst, curInstant) else false
                    val stampText = if (showStamp) formatStamp(createdAt) else ""
                    val switchedSide = !showStamp && hasPrev && prevSide != TimelineSide.NEUTRAL && prevSide != TimelineSide.BOT
                    out.add(TimelineEntry.Collab(id = pendingCollabId!!, peerId = pendingCollabPeer!!, items = curItems, createdAt = createdAt, showStamp = showStamp, stampText = stampText, switchedSide = switchedSide))
                    hasPrev = true
                    prevInstant = curInstant
                    prevSide = TimelineSide.BOT
                }
                pendingCollabId = "collab_${m.id}"
                pendingCollabPeer = peerId
                pendingCollabCreatedAt = m.createdAt
                pendingCollabItems = ArrayList<ChatMessage>(4).apply { add(m) }
            }
        } else {
            val curItems = pendingCollabItems
            if (curItems != null) {
                val createdAt = pendingCollabCreatedAt
                val curInstant = parseIsoInstant(createdAt)
                val pInst = prevInstant
                val showStamp = if (!hasPrev) true else if (curInstant != null && pInst != null) isOver300Seconds(pInst, curInstant) else false
                val stampText = if (showStamp) formatStamp(createdAt) else ""
                val switchedSide = !showStamp && hasPrev && prevSide != TimelineSide.NEUTRAL && prevSide != TimelineSide.BOT
                out.add(TimelineEntry.Collab(id = pendingCollabId!!, peerId = pendingCollabPeer!!, items = curItems, createdAt = createdAt, showStamp = showStamp, stampText = stampText, switchedSide = switchedSide))
                hasPrev = true
                prevInstant = curInstant
                prevSide = TimelineSide.BOT
                pendingCollabId = null
                pendingCollabPeer = null
                pendingCollabCreatedAt = null
                pendingCollabItems = null
            }
            val curInstant = parseIsoInstant(m.createdAt)
            val pInst = prevInstant
            val showStamp = if (!hasPrev) true else if (curInstant != null && pInst != null) isOver300Seconds(pInst, curInstant) else false
            val stampText = if (showStamp) formatStamp(m.createdAt) else ""
            val curSide = timelineMessageSide(m)
            val switchedSide = !showStamp && hasPrev && prevSide != TimelineSide.NEUTRAL && curSide != TimelineSide.NEUTRAL && prevSide != curSide
            out.add(TimelineEntry.Message(msg = m, showStamp = showStamp, stampText = stampText, switchedSide = switchedSide))
            hasPrev = true
            prevInstant = curInstant
            prevSide = curSide
        }
    }
    val tailItems = pendingCollabItems
    if (tailItems != null) {
        val createdAt = pendingCollabCreatedAt
        val curInstant = parseIsoInstant(createdAt)
        val pInst = prevInstant
        val showStamp = if (!hasPrev) true else if (curInstant != null && pInst != null) isOver300Seconds(pInst, curInstant) else false
        val stampText = if (showStamp) formatStamp(createdAt) else ""
        val switchedSide = !showStamp && hasPrev && prevSide != TimelineSide.NEUTRAL && prevSide != TimelineSide.BOT
        out.add(TimelineEntry.Collab(id = pendingCollabId!!, peerId = pendingCollabPeer!!, items = tailItems, createdAt = createdAt, showStamp = showStamp, stampText = stampText, switchedSide = switchedSide))
    }
    return out
}
internal fun liveTurnHasOutput(liveTurn: ai.pebble.android.data.LiveTurn?): Boolean {
    if (liveTurn == null) return false
    if (!liveTurn.text.isNullOrBlank()) return true
    if (!liveTurn.interimText.isNullOrBlank()) return true
    if ((liveTurn.toolCount ?: 0) > 0) return true
    if (!liveTurn.tools.isNullOrEmpty()) return true
    if (!liveTurn.steps.isNullOrEmpty()) return true
    if (!liveTurn.segments.isNullOrEmpty()) return true
    return false
}
@Immutable internal data class LiveReadState(val hasOutput: Boolean, val sessionId: String, val turn: Int)
internal fun liveReadStateOf(liveTurn: ai.pebble.android.data.LiveTurn?): LiveReadState? {
    if (liveTurn == null) return null
    return LiveReadState(
        hasOutput = liveTurnHasOutput(liveTurn),
        sessionId = liveTurn.sessionId?.trim().orEmpty(),
        turn = liveTurn.turn ?: 0,
    )
}
enum class UserMessageDeliveryStatus {
    DELIVERED,
    PROCESSING,
    REPLIED,
}
internal enum class UserMessageStatusGroupKey {
    SENDING,
    QUEUED,
    QUEUED_FRONT,
    DELIVERED,
    PROCESSING,
    REPLIED,
}
internal data class UserStatusVisibilityItem(
    val isUser: Boolean,
    val alwaysShow: Boolean = false,
    val statusKey: UserMessageStatusGroupKey? = null,
    val hasSeparatorBefore: Boolean = false,
    val hidden: Boolean = false,
)
internal fun resolveUserMessageStatusGroupKey(
    sendStatus: ai.pebble.android.data.MessageSendStatus?,
    appliedMode: String?,
    durableStatus: UserMessageDeliveryStatus?,
): UserMessageStatusGroupKey? = when (sendStatus) {
    ai.pebble.android.data.MessageSendStatus.FAILED -> null
    ai.pebble.android.data.MessageSendStatus.SENDING -> UserMessageStatusGroupKey.SENDING
    ai.pebble.android.data.MessageSendStatus.ACCEPTED_QUEUED ->
        if (appliedMode == "queued_front") UserMessageStatusGroupKey.QUEUED_FRONT else UserMessageStatusGroupKey.QUEUED
    ai.pebble.android.data.MessageSendStatus.ACCEPTED_DURABLE_PENDING -> UserMessageStatusGroupKey.DELIVERED
    null -> when (durableStatus ?: UserMessageDeliveryStatus.DELIVERED) {
        UserMessageDeliveryStatus.DELIVERED -> UserMessageStatusGroupKey.DELIVERED
        UserMessageDeliveryStatus.PROCESSING -> UserMessageStatusGroupKey.PROCESSING
        UserMessageDeliveryStatus.REPLIED -> UserMessageStatusGroupKey.REPLIED
    }
}
internal fun computeVisibleUserStatusFlags(
    count: Int,
    describeAt: (Int) -> UserStatusVisibilityItem,
): BooleanArray {
    val visible = BooleanArray(count)
    var nextVisibleKey: UserMessageStatusGroupKey? = null
    for (i in count - 1 downTo 0) {
        val item = describeAt(i)
        if (item.hidden) {
            if (item.hasSeparatorBefore) {
                nextVisibleKey = null
            }
            continue
        }
        if (!item.isUser) {
            nextVisibleKey = null
            continue
        }
        if (item.alwaysShow) {
            visible[i] = true
            nextVisibleKey = null
            continue
        }
        val curKey = item.statusKey
        visible[i] = curKey == null || nextVisibleKey != curKey
        nextVisibleKey = if (item.hasSeparatorBefore) null else curKey
    }
    return visible
}
internal fun computeUserMessageStatuses(
    messages: List<ChatMessage>,
    botBusy: Boolean,
    botCompacting: Boolean,
    liveTurn: ai.pebble.android.data.LiveTurn?,
): Map<String, UserMessageDeliveryStatus> {
    if (messages.isEmpty()) return emptyMap()
    val liveState = liveReadStateOf(liveTurn)
    val statuses = HashMap<String, UserMessageDeliveryStatus>()
    val seenReplySessions = HashSet<String>()
    var seenReplyAnySession = false
    val botWorking = botBusy || botCompacting || liveState != null
    val liveSession = liveState?.sessionId.orEmpty()
    val liveTurnNum = liveState?.turn ?: 0
    for (i in messages.lastIndex downTo 0) {
        val m = messages[i]
        if (m.role == "assistant" || m.role == "agent_reply" || m.role == "card" || m.role == "stage") {
            val sid = m.sessionId?.trim().orEmpty()
            if (sid.isNotEmpty()) seenReplySessions.add(sid) else seenReplyAnySession = true
            continue
        }
        if (m.role != "user" || m.id.isEmpty() || m.sendStatus != null) continue
        val sid = m.sessionId?.trim().orEmpty()
        val hasLaterReply = seenReplyAnySession || if (sid.isEmpty()) seenReplySessions.isNotEmpty() else sid in seenReplySessions
        val hasBotRead = !m.botReadAt.isNullOrBlank()
        val status = when {
            hasLaterReply -> UserMessageDeliveryStatus.REPLIED
            botWorking -> {
                val sessionMatches = liveSession.isEmpty() || sid.isEmpty() || liveSession == sid
                val mTurn = m.turn ?: 0
                val turnMatches = liveTurnNum <= 0 || mTurn <= 0 || mTurn <= liveTurnNum
                val activelyConsumed = (m.steered != true || hasBotRead) && sessionMatches && turnMatches
                if (activelyConsumed) UserMessageDeliveryStatus.PROCESSING else UserMessageDeliveryStatus.DELIVERED
            }
            else -> UserMessageDeliveryStatus.DELIVERED
        }
        statuses[m.id] = status
    }
    return statuses
}
internal fun computeUserMessageStatuses(
    entries: List<TimelineEntry>,
    botBusy: Boolean,
    botCompacting: Boolean,
    liveState: LiveReadState?,
): Map<String, UserMessageDeliveryStatus> {
    if (entries.isEmpty()) return emptyMap()
    val statuses = HashMap<String, UserMessageDeliveryStatus>()
    val seenReplySessions = HashSet<String>()
    var seenReplyAnySession = false
    val botWorking = botBusy || botCompacting || liveState != null
    val liveSession = liveState?.sessionId.orEmpty()
    val liveTurnNum = liveState?.turn ?: 0
    for (i in entries.lastIndex downTo 0) {
        val m = (entries[i] as? TimelineEntry.Message)?.msg ?: continue
        if (m.role == "assistant" || m.role == "agent_reply" || m.role == "card" || m.role == "stage") {
            val sid = m.sessionId?.trim().orEmpty()
            if (sid.isNotEmpty()) seenReplySessions.add(sid) else seenReplyAnySession = true
            continue
        }
        if (m.role != "user" || m.id.isEmpty() || m.sendStatus != null) continue
        val sid = m.sessionId?.trim().orEmpty()
        val hasLaterReply = seenReplyAnySession || if (sid.isEmpty()) seenReplySessions.isNotEmpty() else sid in seenReplySessions
        val hasBotRead = !m.botReadAt.isNullOrBlank()
        val status = when {
            hasLaterReply -> UserMessageDeliveryStatus.REPLIED
            botWorking -> {
                val sessionMatches = liveSession.isEmpty() || sid.isEmpty() || liveSession == sid
                val mTurn = m.turn ?: 0
                val turnMatches = liveTurnNum <= 0 || mTurn <= 0 || mTurn <= liveTurnNum
                val activelyConsumed = (m.steered != true || hasBotRead) && sessionMatches && turnMatches
                if (activelyConsumed) UserMessageDeliveryStatus.PROCESSING else UserMessageDeliveryStatus.DELIVERED
            }
            else -> UserMessageDeliveryStatus.DELIVERED
        }
        statuses[m.id] = status
    }
    return statuses
}
internal fun computeReadUserMessageIds(
    entries: List<TimelineEntry>,
    liveTurn: ai.pebble.android.data.LiveTurn?,
): Set<String> = computeReadUserMessageIds(entries, liveReadStateOf(liveTurn))
internal fun computeReadUserMessageIds(
    entries: List<TimelineEntry>,
    liveState: LiveReadState?,
): Set<String> {
    val statuses = computeUserMessageStatuses(
        entries = entries,
        botBusy = liveState?.hasOutput == true,
        botCompacting = false,
        liveState = if (liveState?.hasOutput == true) liveState else null,
    )
    if (statuses.isEmpty()) return emptySet()
    val readIds = HashSet<String>(statuses.size)
    for ((id, st) in statuses) {
        if (st == UserMessageDeliveryStatus.REPLIED || st == UserMessageDeliveryStatus.PROCESSING) {
            readIds.add(id)
        }
    }
    return readIds
}
internal fun isLiveTurnAlreadyPersisted(liveTurn: ai.pebble.android.data.LiveTurn?, entries: List<TimelineEntry>): Boolean {
    if (liveTurn == null) return false
    val turn = liveTurn.turn ?: return false
    if (turn <= 0) return false
    val liveSession = liveTurn.sessionId.orEmpty()
    var liveText: String? = null
    for (i in entries.lastIndex downTo 0) {
        val msg = (entries[i] as? TimelineEntry.Message)?.msg ?: continue
        if (msg.role == "system" || msg.role == "context_rotation") break
        if (msg.role != "assistant") continue
        if (msg.turn != turn) continue
        if (liveSession.isNotEmpty() && !msg.sessionId.isNullOrEmpty() && msg.sessionId != liveSession) continue
        val candidate = liveText ?: (liveTurn.interimText?.trim().orEmpty().ifEmpty { liveTurn.text?.trim().orEmpty() }).also {
            if (it.isEmpty()) return false
            liveText = it
        }
        if (msg.body.trim() == candidate) return true
    }
    return false
}
@Immutable private data class LiveTurnAnchor(val turnId: String, val sessionId: String?, val turn: Int?, val startedAt: Long, val afterMessageId: String? = null)
private fun timelineEntryContentType(entry: TimelineEntry): String = when (entry) { is TimelineEntry.Collab -> "collab"; is TimelineEntry.Message -> "msg_${entry.msg.role}" }
@Composable private fun LiveTurnSlot(store: PebbleStore, botId: String, bot: ai.pebble.android.data.BotStatus?, index: Int, waiting: Boolean, showThinking: Boolean, inSidebar: Boolean, compact: Boolean = false) { val liveTurn = store.liveTurns[botId] ?: return; LiveTurnCard(store = store, liveTurn = liveTurn, inSidebar = inSidebar, compact = compact, expandKey = liveTurn.turnId.ifEmpty { "live_$botId" }, botId = botId, avatarIndex = index, avatar = bot?.avatar, avatarColor = bot?.color, waiting = waiting, showThinking = showThinking) }
@Composable
internal fun CollabFoldRow(
    store: PebbleStore,
    botId: String,
    botName: String,
    entry: TimelineEntry.Collab,
    isLastGroupForPeer: Boolean,
    expanded: Boolean,
    onToggleExpand: () -> Unit,
    onPreviewMedia: (MessageMedia) -> Unit,
    onOpenMediaInStage: ((MessageMedia) -> Unit)? = null,
) {
    val p = LocalPalette.current
    val reduceMotion = LocalReduceMotion.current
    val haptic = LocalHapticFeedback.current
    val botIndexById = store.botIndexMap()
    val botIdx = (botIndexById[botId] ?: -1).coerceAtLeast(0)
    val botObj = store.bots.getOrNull(botIdx)?.takeIf { it.id == botId } ?: store.botById(botId)
    val peerIdx = botIndexById[entry.peerId] ?: -1
    val peerObj = if (peerIdx >= 0) store.bots.getOrNull(peerIdx) else null
    val peerName = peerObj?.displayName ?: entry.peerId

    val activeTasks = store.tasks[botId].orEmpty()
    val peerTasks = if (entry.peerId.isNotEmpty() && entry.peerId != botId) store.tasks[entry.peerId].orEmpty() else emptyList()
    val peerQueuedItems = peerObj?.queuedItems.orEmpty()
    val status = remember(entry.items, botId, entry.peerId, activeTasks, peerTasks, peerQueuedItems, isLastGroupForPeer) {
        resolveCollabGroupStatus(
            items = entry.items,
            activeBotId = botId,
            peerId = entry.peerId,
            activeTasks = activeTasks,
            peerTasks = peerTasks,
            peerQueuedItems = peerQueuedItems,
            isLastGroupForPeer = isLastGroupForPeer,
        )
    }

    val participants = remember(entry.items, botName, peerName) {
        formatCollabParticipantsLabel(
            firstItem = entry.items.firstOrNull(),
            activeBotName = botName,
            peerName = peerName,
        )
    }
    val fallbackSummary = store.t("collabFallbackSummary")
    val summary = remember(entry.items, fallbackSummary) {
        summarizeCollabGroup(entry.items, fallbackSummary)
    }
    val countText = if (entry.items.size >= 2) {
        store.t("collabCountParens", mapOf("count" to entry.items.size))
    } else {
        ""
    }
    val collabCountText = store.t("collabCount", mapOf("count" to entry.items.size))
    val statusText = when (status) {
        CollabGroupStatus.RUNNING -> store.t("collabStatusRunning")
        CollabGroupStatus.COMPLETED -> store.t("collabStatusCompleted")
        CollabGroupStatus.FAILED -> store.t("collabStatusFailed")
    }
    val collapsedStatusColor = when (status) {
        CollabGroupStatus.RUNNING -> p.busyInk
        CollabGroupStatus.COMPLETED -> p.mute
        CollabGroupStatus.FAILED -> p.danger
    }
    val statusDotColor = when (status) {
        CollabGroupStatus.RUNNING -> p.busy
        CollabGroupStatus.COMPLETED -> p.sageInk
        CollabGroupStatus.FAILED -> p.danger
    }
    val expandedStatusColor = when (status) {
        CollabGroupStatus.RUNNING -> p.busyInk
        CollabGroupStatus.COMPLETED -> p.sageInk
        CollabGroupStatus.FAILED -> p.danger
    }
    val toggleHint = store.t(if (expanded) "collabCollapseHint" else "collabExpandHint")
    val collapsedLeftLine = remember(participants, summary, p.text2, p.mute) {
        buildAnnotatedString {
            withStyle(SpanStyle(color = p.text2, fontWeight = FontWeight.Medium)) {
                append(participants)
            }
            withStyle(SpanStyle(color = p.mute)) {
                append(" \u00b7 ")
                append(summary)
            }
        }
    }
    var expandedItemIds by remember(entry.id) { mutableStateOf<Set<String>>(emptySet()) }
    LaunchedEffect(expanded) {
        if (!expanded && expandedItemIds.isNotEmpty()) {
            expandedItemIds = emptySet()
        }
    }

    val cardShape = CHAT_L3_SHAPE
    val expandedBg = p.card
    val expandedBorder = chatL3Border(p)
    val dividerColor = p.s2.copy(alpha = if (p.dark) 0.65f else 0.8f)

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .then(
                if (expanded) {
                    Modifier
                        .clip(cardShape)
                        .background(expandedBg)
                        .border(CHAT_L3_BORDER_WIDTH, expandedBorder, cardShape)
                        .testTag("collab.fold.expandedContainer")
                } else {
                    Modifier
                },
            )
            .animateContentSize(
                animationSpec = if (reduceMotion) snap() else tween(durationMillis = 200, easing = FastOutSlowInEasing),
            ),
        horizontalAlignment = Alignment.Start,
    ) {
        if (!expanded) {
            L1LightRow(
                onClick = {
                    haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                    onToggleExpand()
                },
                onClickLabel = toggleHint,
                testTag = "collab.fold.row",
            ) {
                Icon(
                    painter = painterResource(PebbleIcons.Hub),
                    contentDescription = null,
                    tint = p.lilacInk,
                    modifier = Modifier.size(scaledIconDp(14.dp)),
                )
                Text(
                    text = collapsedLeftLine,
                    fontSize = PebbleFont.caption,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    if (countText.isNotEmpty()) {
                        Text(
                            text = countText,
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                            maxLines = 1,
                            softWrap = false,
                        )
                    }
                    Text(
                        text = "\u00b7",
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        maxLines = 1,
                        softWrap = false,
                    )
                    if (status == CollabGroupStatus.RUNNING) {
                        BreathingStatusDot(color = p.busy, animate = true)
                    }
                    Text(
                        text = statusText,
                        color = collapsedStatusColor,
                        fontSize = PebbleFont.caption,
                        fontWeight = if (status == CollabGroupStatus.COMPLETED) FontWeight.Normal else FontWeight.Medium,
                        maxLines = 1,
                        softWrap = false,
                    )
                    Icon(
                        painter = painterResource(PebbleIcons.ExpandMore),
                        contentDescription = toggleHint,
                        tint = p.mute,
                        modifier = Modifier.size(scaledIconDp(14.dp)),
                    )
                }
            }
        } else {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(min = 48.dp)
                    .clickable(role = Role.Button, onClickLabel = toggleHint) {
                        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                        onToggleExpand()
                    }
                    .padding(horizontal = 12.dp, vertical = 10.dp)
                    .testTag("collab.fold.row"),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Row(
                    modifier = Modifier.weight(1f),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(5.dp),
                ) {
                    Text(
                        text = participants,
                        color = p.text,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f, fill = false),
                    )
                    Text(
                        text = "\u00b7",
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        maxLines = 1,
                        softWrap = false,
                    )
                    Text(
                        text = collabCountText,
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        maxLines = 1,
                        softWrap = false,
                    )
                }
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(5.dp),
                ) {
                    Box(
                        modifier = Modifier
                            .size(6.dp)
                            .clip(CircleShape)
                            .background(statusDotColor),
                    )
                    Text(
                        text = statusText,
                        color = expandedStatusColor,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.Medium,
                        maxLines = 1,
                        softWrap = false,
                    )
                    Icon(
                        painter = painterResource(PebbleIcons.ExpandLess),
                        contentDescription = toggleHint,
                        tint = p.mute,
                        modifier = Modifier.size(scaledIconDp(14.dp)),
                    )
                }
            }
            HorizontalDivider(
                modifier = Modifier.padding(horizontal = 12.dp),
                thickness = 0.5.dp,
                color = dividerColor,
            )
            Column(modifier = Modifier.fillMaxWidth()) {
                entry.items.forEachIndexed { idx, m ->
                    if (idx > 0) {
                        HorizontalDivider(
                            modifier = Modifier
                                .padding(horizontal = 12.dp)
                                .testTag("collab.fold.itemDivider"),
                            thickness = 0.5.dp,
                            color = dividerColor,
                        )
                    }
                    val stamp = remember(entry.items, idx) {
                        val cur = m.createdAt
                        if (cur.isNullOrBlank()) null
                        else if (idx == 0) null
                        else {
                            val prev = entry.items[idx - 1].createdAt
                            val t1 = parseIsoInstant(prev)?.toEpochMilli()
                            val t2 = parseIsoInstant(cur)?.toEpochMilli()
                            if (t1 != null && t2 != null && (t2 - t1) <= 300_000L) null
                            else formatStamp(cur).ifBlank { null }
                        }
                    }
                    val isOut = m.role == "bot_out"
                    CollabEntryItem(
                        store = store,
                        msg = m,
                        stamp = stamp,
                        isOut = isOut,
                        senderId = if (isOut) botId else entry.peerId,
                        senderIdx = if (isOut) botIdx else peerIdx.coerceAtLeast(0),
                        senderObj = if (isOut) botObj else peerObj,
                        senderName = if (isOut) botName else peerName,
                        targetName = if (isOut) peerName else botName,
                        accentInk = p.accent,
                        surface = expandedBg,
                        expanded = expandedItemIds.contains(m.id),
                        onToggleExpand = {
                            expandedItemIds = if (expandedItemIds.contains(m.id)) {
                                expandedItemIds - m.id
                            } else {
                                expandedItemIds + m.id
                            }
                        },
                        onPreviewMedia = onPreviewMedia,
                        onOpenMediaInStage = onOpenMediaInStage,
                        flat = true,
                    )
                }
            }
        }
    }
}
@Composable
private fun UnreadMessagesDivider(label: String) {
    val p = LocalPalette.current
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .padding(vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        HorizontalDivider(modifier = Modifier.weight(1f), thickness = 0.5.dp, color = p.s2)
        Text(
            text = label,
            color = p.text2,
            fontSize = PebbleFont.caption,
            fontWeight = FontWeight.Medium,
            maxLines = 1,
        )
        HorizontalDivider(modifier = Modifier.weight(1f), thickness = 0.5.dp, color = p.s2)
    }
}
@Immutable
internal data class ChatStreamRenderPlan(
    val lastCollabEntryIdByPeer: Map<String, String>,
    val collabStatusByEntryId: Map<String, CollabGroupStatus>,
    val overlayPlan: TimelineOverlayPlan,
    val beforeSegments: List<BackgroundActivitySegment>,
    val afterSegments: List<BackgroundActivitySegment>,
    val trailingSegments: List<BackgroundActivitySegment>,
    val unreadDividerElementId: String?,
    val segmentIndex: ChatStreamSegmentIndex,
    val isCompacting: Boolean,
    val hasInlineLive: Boolean,
    val hasInlineFallbackBusy: Boolean,
    val liveInsertIdx: Int,
    val hasMidLiveIndicator: Boolean,
    val hasTrailingLiveOrCompacting: Boolean,
    val waitingHuman: Boolean,
    val isBotBusy: Boolean,
    val lastTurnIndex: Int,
    val userMsgStatuses: Map<String, UserMessageDeliveryStatus>,
    val showUserStatusFlags: BooleanArray,
    val messagesIsEmpty: Boolean,
    val userQueuedItems: List<QueuedItem>,
    val userQueuedCount: Int,
    val queueHeld: Boolean,
    val revealedQueue: RevealedQueueState,
    val botWakeups: List<ai.pebble.android.data.DeferredWakeup>,
)

@Composable
internal fun rememberChatStreamPlan(
    store: PebbleStore,
    botId: String,
    bot: ai.pebble.android.data.BotStatus?,
    timelineEntries: List<TimelineEntry>,
    botApprovals: List<ai.pebble.android.data.PendingApproval>,
    botQuestions: List<ai.pebble.android.data.PendingQuestion>,
    botSecrets: List<ai.pebble.android.data.PendingSecretRequest>,
    isEmptyMessages: Boolean,
    isLoadingOlder: Boolean,
    unreadDividerEntryId: String?,
): ChatStreamRenderPlan {
    val lastCollabEntryIdByPeer = remember(timelineEntries) {
        var map: HashMap<String, String>? = null
        for (i in timelineEntries.indices) {
            val e = timelineEntries[i] as? TimelineEntry.Collab ?: continue
            (map ?: HashMap<String, String>(4).also { map = it })[e.peerId] = e.id
        }
        map ?: emptyMap()
    }
    val stageTaskIds = remember(timelineEntries) {
        var set: HashSet<String>? = null
        for (i in timelineEntries.indices) {
            val m = (timelineEntries[i] as? TimelineEntry.Message)?.msg ?: continue
            if (m.role != "stage") continue
            val st = m.stage ?: continue
            if (st.resolvedKind == ai.pebble.android.data.StageKind.TASK && !st.taskId.isNullOrBlank()) {
                val target = set ?: HashSet<String>(4).also { set = it }
                target.add(st.taskId)
            }
        }
        set ?: emptySet()
    }
    val trailingLiveTasks by remember(store, botId, stageTaskIds) {
        derivedStateOf {
            store.tasks[botId].orEmpty().filter { tk ->
                tk.rippleId.isNullOrBlank() &&
                    !tk.isCrossBotCollab &&
                    isSubBotLive(tk.status, tk.stalledAt) &&
                    tk.id !in stageTaskIds
            }
        }
    }
    val rawQueuedItems = bot?.queuedItems.orEmpty()
    val durableMessagesForQueueFilter = store.msgs[botId].orEmpty()
    val queuedItems = remember(rawQueuedItems, durableMessagesForQueueFilter) {
        ai.pebble.android.data.filterUnpersistedQueuedItems(rawQueuedItems, durableMessagesForQueueFilter)
    }
    val rawQueuedCount = if (rawQueuedItems.isNotEmpty()) queuedItems.size else (bot?.queued ?: 0)
    val userQueuedItems = remember(queuedItems) { visibleUserQueuedItems(queuedItems) }
    val userQueuedCount = remember(queuedItems, rawQueuedCount) { effectiveUserQueuedCount(queuedItems, rawQueuedCount) }
    val queueHeld = bot?.queueHeld == true
    val revealedQueue = rememberRevealedQueueState(items = queuedItems, queuedCount = rawQueuedCount, queueHeld = queueHeld)
    val botPendingWakeups = bot?.pendingWakeups
    val botWakeups by remember(store, botId, botPendingWakeups) {
        derivedStateOf { store.pendingWakeupsFor("bot", botId, fallback = botPendingWakeups) }
    }
    val hasQueued = userQueuedCount > 0 || queueHeld || botWakeups.isNotEmpty()
    val messagesIsEmpty = isEmptyMessages && trailingLiveTasks.isEmpty() && botApprovals.isEmpty() && botQuestions.isEmpty() && botSecrets.isEmpty() && !hasQueued
    val overlayPlan = remember(timelineEntries, trailingLiveTasks, botApprovals, botQuestions, botSecrets) {
        groupTimelineOverlays(
            entries = timelineEntries,
            tasks = trailingLiveTasks,
            approvals = botApprovals,
            questions = botQuestions,
            secrets = botSecrets,
        )
    }
    val isCompacting = bot?.compacting == true
    val liveAnchor by remember(store, botId, isCompacting, timelineEntries) {
        derivedStateOf {
            if (isCompacting) {
                null
            } else {
                val live = store.liveTurns[botId]
                if (live == null || isLiveTurnAlreadyPersisted(live, timelineEntries)) {
                    null
                } else {
                    LiveTurnAnchor(live.turnId, live.sessionId, live.turn, live.startedAt, live.afterMessageId)
                }
            }
        }
    }
    val hasInlineLive = liveAnchor != null && !isCompacting
    val hasInlineFallbackBusy = !hasInlineLive && !isCompacting && bot?.isBusy == true
    val waitingHuman = botApprovals.isNotEmpty() || botQuestions.isNotEmpty() || botSecrets.isNotEmpty()
    val isBotBusy = bot?.isBusy == true || isCompacting || liveAnchor != null
    val lastTurnIndex = remember(timelineEntries) {
        timelineEntries.indexOfLast { e ->
            e is TimelineEntry.Message && (e.msg.role == "user" || e.msg.role == "assistant")
        }
    }
    val liveReadState by remember(store, botId, isCompacting) {
        derivedStateOf {
            if (isCompacting) null else liveReadStateOf(store.liveTurns[botId])
        }
    }
    val userMsgStatuses = remember(timelineEntries, bot?.isBusy, isCompacting, liveReadState) {
        computeUserMessageStatuses(
            entries = timelineEntries,
            botBusy = bot?.isBusy == true,
            botCompacting = isCompacting,
            liveState = liveReadState,
        )
    }
    val liveInsertIdx = remember(timelineEntries, hasInlineLive, liveAnchor, userQueuedCount, store.serverSupportsLiveTurnAnchor) {
        if (hasInlineLive) {
            findLiveTurnInsertIndex(
                entries = timelineEntries,
                sessionId = liveAnchor!!.sessionId,
                turn = liveAnchor!!.turn,
                queuedCount = userQueuedCount,
                liveStartedAtMs = liveAnchor!!.startedAt,
                afterMessageId = liveAnchor!!.afterMessageId,
                deterministicAnchor = store.serverSupportsLiveTurnAnchor,
            )
        } else {
            timelineEntries.size
        }
    }
    val showToolsFlag = store.resolvedUIMode.chatFlag("tools")
    val showSubagentsFlag = store.resolvedUIMode.chatFlag("subagents")
    val hasMidLiveIndicator = (hasInlineLive || hasInlineFallbackBusy) && liveInsertIdx < timelineEntries.size
    val hasTrailingLiveOrCompacting = isCompacting ||
        (liveAnchor != null && liveInsertIdx >= timelineEntries.size) ||
        (bot?.isBusy == true && liveInsertIdx >= timelineEntries.size)
    val showUserStatusFlags = remember(timelineEntries, userMsgStatuses, overlayPlan, hasMidLiveIndicator, liveInsertIdx, showToolsFlag, showSubagentsFlag) {
        computeVisibleUserStatusFlags(timelineEntries.size) { idx ->
            val entry = timelineEntries[idx]
            val hasOverlayBefore = !overlayPlan.byRowIndex[idx].isNullOrEmpty()
            val hasLiveBefore = hasMidLiveIndicator && idx == liveInsertIdx
            val hasSepBefore = entry.showStamp || hasOverlayBefore || hasLiveBefore
            when (entry) {
                is TimelineEntry.Collab -> UserStatusVisibilityItem(isUser = false, hasSeparatorBefore = hasSepBefore)
                is TimelineEntry.Message -> {
                    val m = entry.msg
                    if (m.role == "agent_reply" && !showToolsFlag) {
                        val hasTools = m.tools.orEmpty().any { it.isNotBlank() }
                        val hasText = m.body.isNotBlank()
                        if (hasTools || !hasText) {
                            return@computeVisibleUserStatusFlags UserStatusVisibilityItem(
                                isUser = false,
                                hasSeparatorBefore = hasSepBefore,
                                hidden = true,
                            )
                        }
                    }
                    if (m.role == "stage" && !showSubagentsFlag) {
                        val st = m.stage
                        val isSubBotRef = st != null && (
                            (st.resolvedKind == ai.pebble.android.data.StageKind.TASK && !st.taskId.isNullOrBlank()) ||
                                (st.resolvedKind == ai.pebble.android.data.StageKind.RIPPLE && !st.rippleId.isNullOrBlank())
                            )
                        if (isSubBotRef) {
                            return@computeVisibleUserStatusFlags UserStatusVisibilityItem(
                                isUser = false,
                                hasSeparatorBefore = hasSepBefore,
                                hidden = true,
                            )
                        }
                    }
                    if (m.role != "user") {
                        UserStatusVisibilityItem(isUser = false, hasSeparatorBefore = hasSepBefore)
                    } else if (m.sendStatus == ai.pebble.android.data.MessageSendStatus.FAILED) {
                        UserStatusVisibilityItem(isUser = true, alwaysShow = true, hasSeparatorBefore = hasSepBefore)
                    } else {
                        val durableStatus = if (m.sendStatus == null) (userMsgStatuses[m.id] ?: UserMessageDeliveryStatus.DELIVERED) else null
                        UserStatusVisibilityItem(
                            isUser = true,
                            statusKey = resolveUserMessageStatusGroupKey(m.sendStatus, m.appliedMode, durableStatus),
                            hasSeparatorBefore = hasSepBefore,
                        )
                    }
                }
            }
        }
    }
    val botTasks = store.tasks[botId].orEmpty()
    val botRipples = store.ripples[botId].orEmpty()
    val botTasksById = remember(botTasks) {
        if (botTasks.isEmpty()) emptyMap() else botTasks.associateBy { it.id }
    }
    val botRipplesById = remember(botRipples) {
        if (botRipples.isEmpty()) emptyMap() else botRipples.associateBy { it.id }
    }
    val collabStatusByEntryId = remember(timelineEntries, botId, botTasks, lastCollabEntryIdByPeer, store.tasks, store.bots) {
        var map: HashMap<String, CollabGroupStatus>? = null
        val botIndexById = store.botIndexMap()
        for (i in timelineEntries.indices) {
            val e = timelineEntries[i] as? TimelineEntry.Collab ?: continue
            val peerIdx = botIndexById[e.peerId] ?: -1
            val peerObj = if (peerIdx >= 0) store.bots.getOrNull(peerIdx) else null
            val peerTasks = if (e.peerId.isNotEmpty() && e.peerId != botId) store.tasks[e.peerId].orEmpty() else emptyList()
            val status = resolveCollabGroupStatus(
                items = e.items,
                activeBotId = botId,
                peerId = e.peerId,
                activeTasks = botTasks,
                peerTasks = peerTasks,
                peerQueuedItems = peerObj?.queuedItems.orEmpty(),
                isLastGroupForPeer = lastCollabEntryIdByPeer[e.peerId] == e.id,
            )
            (map ?: HashMap<String, CollabGroupStatus>(4).also { map = it })[e.id] = status
        }
        map ?: emptyMap()
    }
    val taskLookup: (String, String) -> BotTask? = remember(store, botId, botTasksById) {
        { taskId, targetBotId ->
            if (targetBotId == botId) {
                botTasksById[taskId]
            } else {
                store.tasks[targetBotId]?.firstOrNull { it.id == taskId } ?: botTasksById[taskId]
            }
        }
    }
    val rippleLookup: (String, String) -> ai.pebble.android.data.Ripple? = remember(store, botId, botRipplesById) {
        { rippleId, targetBotId ->
            if (targetBotId == botId) {
                botRipplesById[rippleId]
            } else {
                store.ripples[targetBotId]?.firstOrNull { it.id == rippleId } ?: botRipplesById[rippleId]
            }
        }
    }
    val segmentSplit = remember(
        timelineEntries,
        overlayPlan,
        botId,
        showToolsFlag,
        showSubagentsFlag,
        unreadDividerEntryId,
        collabStatusByEntryId,
        taskLookup,
        rippleLookup,
        liveInsertIdx,
        hasMidLiveIndicator,
        hasTrailingLiveOrCompacting,
    ) {
        if (hasMidLiveIndicator) {
            val beforeBuilt = buildBackgroundActivityStreamSegments(
                entries = timelineEntries,
                startIndex = 0,
                endIndexExclusive = liveInsertIdx,
                overlayByRowIndex = overlayPlan.byRowIndex,
                trailingOverlays = emptyList(),
                botId = botId,
                showTools = showToolsFlag,
                showSubagents = showSubagentsFlag,
                unreadDividerEntryId = unreadDividerEntryId,
                collabStatusByEntryId = collabStatusByEntryId,
                taskLookup = taskLookup,
                rippleLookup = rippleLookup,
            )
            val afterBuilt = buildBackgroundActivityStreamSegments(
                entries = timelineEntries,
                startIndex = liveInsertIdx,
                endIndexExclusive = timelineEntries.size,
                overlayByRowIndex = overlayPlan.byRowIndex,
                trailingOverlays = overlayPlan.trailing,
                botId = botId,
                showTools = showToolsFlag,
                showSubagents = showSubagentsFlag,
                unreadDividerEntryId = unreadDividerEntryId,
                collabStatusByEntryId = collabStatusByEntryId,
                taskLookup = taskLookup,
                rippleLookup = rippleLookup,
            )
            StreamSegmentSplit(
                before = beforeBuilt.segments,
                after = afterBuilt.segments,
                trailing = emptyList(),
                unreadDividerElementId = beforeBuilt.unreadDividerElementId ?: afterBuilt.unreadDividerElementId,
            )
        } else if (hasTrailingLiveOrCompacting) {
            val beforeBuilt = buildBackgroundActivityStreamSegments(
                entries = timelineEntries,
                startIndex = 0,
                endIndexExclusive = timelineEntries.size,
                overlayByRowIndex = overlayPlan.byRowIndex,
                trailingOverlays = emptyList(),
                botId = botId,
                showTools = showToolsFlag,
                showSubagents = showSubagentsFlag,
                unreadDividerEntryId = unreadDividerEntryId,
                collabStatusByEntryId = collabStatusByEntryId,
                taskLookup = taskLookup,
                rippleLookup = rippleLookup,
            )
            val trailingSegs = if (overlayPlan.trailing.isEmpty()) {
                emptyList()
            } else {
                groupBackgroundActivityElements(
                    elements = overlayPlan.trailing.map { ChatStreamElement.Overlay(it) },
                    botId = botId,
                    showTools = showToolsFlag,
                    showSubagents = showSubagentsFlag,
                    collabStatusByEntryId = collabStatusByEntryId,
                    taskLookup = taskLookup,
                    rippleLookup = rippleLookup,
                )
            }
            StreamSegmentSplit(
                before = beforeBuilt.segments,
                after = emptyList(),
                trailing = trailingSegs,
                unreadDividerElementId = beforeBuilt.unreadDividerElementId,
            )
        } else {
            val combinedBuilt = buildBackgroundActivityStreamSegments(
                entries = timelineEntries,
                startIndex = 0,
                endIndexExclusive = timelineEntries.size,
                overlayByRowIndex = overlayPlan.byRowIndex,
                trailingOverlays = overlayPlan.trailing,
                botId = botId,
                showTools = showToolsFlag,
                showSubagents = showSubagentsFlag,
                unreadDividerEntryId = unreadDividerEntryId,
                collabStatusByEntryId = collabStatusByEntryId,
                taskLookup = taskLookup,
                rippleLookup = rippleLookup,
            )
            StreamSegmentSplit(
                before = combinedBuilt.segments,
                after = emptyList(),
                trailing = emptyList(),
                unreadDividerElementId = combinedBuilt.unreadDividerElementId,
            )
        }
    }
    val beforeSegments = segmentSplit.before
    val afterSegments = segmentSplit.after
    val trailingSegments = segmentSplit.trailing
    val unreadDividerElementId = segmentSplit.unreadDividerElementId
    val topHeaderOffset = if (!messagesIsEmpty && isLoadingOlder) 1 else 0
    val segmentIndex = remember(beforeSegments, hasMidLiveIndicator, afterSegments, hasTrailingLiveOrCompacting, trailingSegments, topHeaderOffset) {
        buildChatStreamSegmentIndex(
            beforeSegments = beforeSegments,
            hasMidLiveIndicator = hasMidLiveIndicator,
            afterSegments = afterSegments,
            hasTrailingLiveOrCompacting = hasTrailingLiveOrCompacting,
            trailingSegments = trailingSegments,
            topHeaderOffset = topHeaderOffset,
        )
    }
    return ChatStreamRenderPlan(
        lastCollabEntryIdByPeer = lastCollabEntryIdByPeer,
        collabStatusByEntryId = collabStatusByEntryId,
        overlayPlan = overlayPlan,
        beforeSegments = beforeSegments,
        afterSegments = afterSegments,
        trailingSegments = trailingSegments,
        unreadDividerElementId = unreadDividerElementId,
        segmentIndex = segmentIndex,
        isCompacting = isCompacting,
        hasInlineLive = hasInlineLive,
        hasInlineFallbackBusy = hasInlineFallbackBusy,
        liveInsertIdx = liveInsertIdx,
        hasMidLiveIndicator = hasMidLiveIndicator,
        hasTrailingLiveOrCompacting = hasTrailingLiveOrCompacting,
        waitingHuman = waitingHuman,
        isBotBusy = isBotBusy,
        lastTurnIndex = lastTurnIndex,
        userMsgStatuses = userMsgStatuses,
        showUserStatusFlags = showUserStatusFlags,
        messagesIsEmpty = messagesIsEmpty,
        userQueuedItems = userQueuedItems,
        userQueuedCount = userQueuedCount,
        queueHeld = queueHeld,
        revealedQueue = revealedQueue,
        botWakeups = botWakeups,
    )
}

private data class StreamSegmentSplit(
    val before: List<BackgroundActivitySegment>,
    val after: List<BackgroundActivitySegment>,
    val trailing: List<BackgroundActivitySegment>,
    val unreadDividerElementId: String?,
)

@Composable internal fun ChatMessageList(store: PebbleStore, botId: String, bot: ai.pebble.android.data.BotStatus?, index: Int, botName: String, pal: ai.pebble.android.ui.theme.BotAccent, inDesktopSidebar: Boolean, compact: Boolean, listState: androidx.compose.foundation.lazy.LazyListState, timelineEntries: List<TimelineEntry>, botApprovals: List<ai.pebble.android.data.PendingApproval>, botQuestions: List<ai.pebble.android.data.PendingQuestion>, botSecrets: List<ai.pebble.android.data.PendingSecretRequest> = emptyList(), sendErr: String, isEmptyMessages: Boolean, isSyncingMessages: Boolean = false, showSyncIndicator: Boolean = false, isLoadingOlder: Boolean = false, isLoadingNewer: Boolean = false, unreadDividerEntryId: String? = null, onCollabClick: (String) -> Unit, onPreviewMedia: (MessageMedia) -> Unit, onOpenStageRef: (ai.pebble.android.data.StageRef) -> Unit = {}, onOpenDesktop: ((String, String?) -> Unit)? = null, onReplyMessage: ((ChatMessage, String?) -> Unit)? = null, onForwardMessage: ((ChatMessage) -> Unit)? = null, onStartMultiSelect: ((ChatMessage) -> Unit)? = null, onOpenMergedForward: ((ChatMessage) -> Unit)? = null, multiSelectMode: Boolean = false, selectedMessageIds: Set<String> = emptySet(), onToggleSelectMessage: ((ChatMessage) -> Unit)? = null, onSelectTextMessage: ((ChatMessage) -> Unit)? = null, onJumpToMessage: ((String) -> Unit)? = null, onRetryFailedMessage: ((ChatMessage) -> Unit)? = null, onDeleteFailedMessage: ((ChatMessage) -> Unit)? = null, onDismissKeyboard: (() -> Unit)? = null, highlightEntryId: String? = null, highlightAlpha: () -> Float = { 0f }, bottomContentPadding: androidx.compose.ui.unit.Dp = 128.dp, onLayoutSettled: () -> Unit = {}, onQueueError: (String) -> Unit = {}, streamPlan: ChatStreamRenderPlan? = null, expandedCollabIds: MutableMap<String, Boolean>? = null, expandedBgActivityIds: MutableMap<String, Boolean>? = null) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val expandedBubbleIds = store.expandedBubbleIds
    val resolvedExpandedCollabIds = expandedCollabIds ?: remember(botId) { mutableStateMapOf<String, Boolean>() }
    val resolvedExpandedBgActivityIds = expandedBgActivityIds ?: remember(botId) { mutableStateMapOf<String, Boolean>() }
    val plan = streamPlan ?: rememberChatStreamPlan(
        store = store,
        botId = botId,
        bot = bot,
        timelineEntries = timelineEntries,
        botApprovals = botApprovals,
        botQuestions = botQuestions,
        botSecrets = botSecrets,
        isEmptyMessages = isEmptyMessages,
        isLoadingOlder = isLoadingOlder,
        unreadDividerEntryId = unreadDividerEntryId,
    )
    val onOpenCollabMediaInStage: (MessageMedia) -> Unit = remember(onOpenStageRef) {
        { media ->
            val displayName = media.name?.trim()?.takeIf { it.isNotEmpty() } ?: media.id
            onOpenStageRef(
                ai.pebble.android.data.StageRef(
                    id = "media:${media.id}",
                    kind = "file",
                    title = displayName,
                    subtitle = media.size?.takeIf { it > 0L }?.let { ai.pebble.android.data.formatByteSize(it, includeGb = false) },
                    path = displayName,
                    url = media.url,
                ),
            )
        }
    }
    val onSteerQueuedMessage: (ChatMessage) -> Unit = remember(store, botId, scope, onQueueError) {
        { target ->
            val qid = target.queueItemId ?: 0L
            if (qid > 0L) {
                scope.launch {
                    runCatching { store.steerBotQueueItem(botId, qid) }
                        .onFailure { onQueueError(it.message ?: store.t("sendFailed")) }
                }
            }
        }
    }
    val onDeleteQueuedMessage: (ChatMessage) -> Unit = remember(store, botId, scope, onQueueError) {
        { target ->
            val qid = target.queueItemId ?: 0L
            if (qid > 0L) {
                scope.launch {
                    runCatching { store.deleteBotQueueItem(botId, qid) }
                        .onFailure { onQueueError(it.message ?: store.t("sendFailed")) }
                }
            }
        }
    }
    val highlightColor = p.sel
    fun Modifier.searchFlash(entryId: String): Modifier =
        if (entryId != highlightEntryId) this else drawBehind { val a = highlightAlpha(); if (a > 0f) { drawRoundRect(color = highlightColor.copy(alpha = a), cornerRadius = CornerRadius(12.dp.toPx())) } }
    val hPad = chatHorizontalPadding(compact = compact, inDesktopSidebar = inDesktopSidebar)
    val showThinkingFlag = ai.pebble.android.data.ChatDetailVisibility.showThinking(store.resolvedUIMode)
    val botTasks = store.tasks[botId].orEmpty()
    val botRipples = store.ripples[botId].orEmpty()
    val unreadDividerLabel = if (plan.unreadDividerElementId != null) store.t("chatUnreadDivider") else ""
    val loadingOlderLabel = if (isLoadingOlder) store.t("chatLoadingOlder") else ""
    val loadingNewerLabel = if (isLoadingNewer) store.t("chatLoadingNewer") else ""
    val liveTurnExtraTopDp = remember(plan.beforeSegments) {
        val prev = plan.beforeSegments.lastOrNull() ?: return@remember 0.dp
        val prevSide = when (prev) {
            is BackgroundActivitySegment.Bundle -> TimelineSide.BOT
            is BackgroundActivitySegment.Single -> when (val el = prev.element) {
                is ChatStreamElement.Entry -> timelineEntrySide(el.entry)
                is ChatStreamElement.Overlay -> TimelineSide.BOT
            }
        }
        val gap = if (prevSide == TimelineSide.USER) ChatGapTier.TURN else ChatGapTier.NORMAL
        (gap.dp - CHAT_GAP_TIGHT).coerceAtLeast(0.dp)
    }

    @Composable
    fun RenderSegment(segment: BackgroundActivitySegment, prevSegment: BackgroundActivitySegment?, isFirstInStream: Boolean) {
        val extraTopDp = if (isFirstInStream) 0.dp else resolveSegmentExtraTopDp(prevSegment, segment, botTasks = botTasks, botRipples = botRipples)
        val showUnread = plan.unreadDividerElementId != null && firstElementIdOf(segment) == plan.unreadDividerElementId
        when (segment) {
            is BackgroundActivitySegment.Single -> {
                when (val el = segment.element) {
                    is ChatStreamElement.Overlay -> {
                        Column(
                            modifier = Modifier
                                .widthIn(max = ChatThreadMaxWidth)
                                .fillMaxWidth()
                                .padding(top = extraTopDp),
                            verticalArrangement = Arrangement.spacedBy(CHAT_GAP_TIGHT),
                        ) {
                            if (showUnread) { UnreadMessagesDivider(label = unreadDividerLabel) }
                            TimelineOverlayRow(
                                overlay = el.overlay,
                                store = store,
                                botId = botId,
                                pal = pal,
                                inDesktopSidebar = inDesktopSidebar,
                                onOpenStageRef = onOpenStageRef,
                                onOpenDesktop = onOpenDesktop,
                            )
                        }
                    }
                    is ChatStreamElement.Entry -> {
                        val entry = el.entry
                        val origIdx = el.origIndex
                        Column(
                            modifier = Modifier
                                .widthIn(max = ChatThreadMaxWidth)
                                .fillMaxWidth()
                                .padding(top = extraTopDp)
                                .searchFlash(entry.id),
                            verticalArrangement = Arrangement.spacedBy(CHAT_GAP_TIGHT),
                        ) {
                            if (showUnread) { UnreadMessagesDivider(label = unreadDividerLabel) }
                            if (entry.showStamp) { Text(text = entry.stampText.ifEmpty { formatStamp(entry.createdAt) }, color = p.mute, fontSize = PebbleFont.caption, textAlign = TextAlign.Center, modifier = Modifier.fillMaxWidth().padding(top = if (isFirstInStream) 4.dp else 0.dp, bottom = 4.dp)) }
                            when (entry) {
                                is TimelineEntry.Collab -> {
                                    val isExpanded = resolvedExpandedCollabIds[entry.id] == true
                                    CollabFoldRow(
                                        store = store,
                                        botId = botId,
                                        botName = botName,
                                        entry = entry,
                                        isLastGroupForPeer = plan.lastCollabEntryIdByPeer[entry.peerId] == entry.id,
                                        expanded = isExpanded,
                                        onToggleExpand = {
                                            if (resolvedExpandedCollabIds[entry.id] == true) resolvedExpandedCollabIds.remove(entry.id)
                                            else resolvedExpandedCollabIds[entry.id] = true
                                        },
                                        onPreviewMedia = onPreviewMedia,
                                        onOpenMediaInStage = onOpenCollabMediaInStage,
                                    )
                                }
                                is TimelineEntry.Message -> {
                                    val msgId = entry.msg.id
                                    val expandKey = entry.id
                                    val toggleExpanded: () -> Unit = remember(expandedBubbleIds, expandKey) {
                                        {
                                            if (expandedBubbleIds[expandKey] == true) expandedBubbleIds.remove(expandKey)
                                            else expandedBubbleIds[expandKey] = true
                                        }
                                    }
                                    MessageBubble(
                                        store = store,
                                        msg = entry.msg,
                                        soft = pal.bubbleBg,
                                        bubbleText = pal.bubbleText,
                                        onPreviewMedia = onPreviewMedia,
                                        botId = botId,
                                        botName = botName,
                                        accentColor = pal.collabInk,
                                        checkAccentColor = pal.accent,
                                        checkOnAccentColor = pal.onAccent,
                                        inSidebar = inDesktopSidebar,
                                        compact = compact,
                                        hasLaterTurn = plan.lastTurnIndex > origIdx,
                                        isBotBusy = plan.isBotBusy,
                                        supportsSteer = bot?.supportsSteer == true,
                                        userStatus = if (entry.msg.role == "user") plan.userMsgStatuses[msgId] else null,
                                        showUserStatus = if (entry.msg.role == "user") plan.showUserStatusFlags.getOrElse(origIdx) { true } else true,
                                        onOpenStageRef = onOpenStageRef,
                                        onOpenDesktop = onOpenDesktop,
                                        onReply = onReplyMessage,
                                        onForward = onForwardMessage,
                                        onStartMultiSelect = onStartMultiSelect,
                                        onOpenMergedForward = onOpenMergedForward,
                                        multiSelectMode = multiSelectMode,
                                        isSelected = multiSelectMode && msgId in selectedMessageIds,
                                        onToggleSelect = onToggleSelectMessage,
                                        onSelectText = onSelectTextMessage,
                                        onJumpToMessage = onJumpToMessage,
                                        onRetryFailed = onRetryFailedMessage,
                                        onDeleteFailed = onDeleteFailedMessage,
                                        onSteerQueued = onSteerQueuedMessage,
                                        onDeleteQueued = onDeleteQueuedMessage,
                                        collabInk = pal.collabInk,
                                        isBodyExpanded = expandedBubbleIds[expandKey] == true,
                                        onToggleBodyExpanded = toggleExpanded,
                                    )
                                }
                            }
                        }
                    }
                }
            }
            is BackgroundActivitySegment.Bundle -> {
                val bundle = segment.bundle
                val leadingEntry = (bundle.items.firstOrNull()?.element as? ChatStreamElement.Entry)?.entry
                val showStamp = leadingEntry?.showStamp == true
                Column(
                    modifier = Modifier
                        .widthIn(max = ChatThreadMaxWidth)
                        .fillMaxWidth()
                        .padding(top = extraTopDp),
                    verticalArrangement = Arrangement.spacedBy(CHAT_GAP_TIGHT),
                ) {
                    if (showUnread) { UnreadMessagesDivider(label = unreadDividerLabel) }
                    if (showStamp && leadingEntry != null) {
                        Text(
                            text = leadingEntry.stampText.ifEmpty { formatStamp(leadingEntry.createdAt) },
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                            textAlign = TextAlign.Center,
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(top = if (isFirstInStream) 4.dp else 0.dp, bottom = 4.dp),
                        )
                    }
                    BackgroundActivityBundleRow(
                        store = store,
                        botId = botId,
                        botName = botName,
                        pal = pal,
                        bundle = bundle,
                        expanded = isBackgroundActivityExpanded(resolvedExpandedBgActivityIds, bundle.id),
                        inSidebar = inDesktopSidebar,
                        compact = compact,
                        isBotBusy = plan.isBotBusy,
                        supportsSteer = bot?.supportsSteer == true,
                        lastCollabEntryIdByPeer = plan.lastCollabEntryIdByPeer,
                        expandedCollabIds = resolvedExpandedCollabIds,
                        expandedBubbleIds = expandedBubbleIds,
                        highlightEntryId = highlightEntryId,
                        highlightAlpha = highlightAlpha,
                        onToggleExpand = {
                            if (resolvedExpandedBgActivityIds[bundle.id] == true) {
                                resolvedExpandedBgActivityIds.remove(bundle.id)
                            } else {
                                resolvedExpandedBgActivityIds[bundle.id] = true
                            }
                        },
                        onPreviewMedia = onPreviewMedia,
                        onOpenCollabMediaInStage = onOpenCollabMediaInStage,
                        onOpenStageRef = onOpenStageRef,
                        onOpenDesktop = onOpenDesktop,
                        onReplyMessage = onReplyMessage,
                        onForwardMessage = onForwardMessage,
                        onStartMultiSelect = onStartMultiSelect,
                        onOpenMergedForward = onOpenMergedForward,
                        multiSelectMode = multiSelectMode,
                        selectedMessageIds = selectedMessageIds,
                        onToggleSelectMessage = onToggleSelectMessage,
                        onSelectTextMessage = onSelectTextMessage,
                        onJumpToMessage = onJumpToMessage,
                        onRetryFailedMessage = onRetryFailedMessage,
                        onDeleteFailedMessage = onDeleteFailedMessage,
                        onSteerQueuedMessage = onSteerQueuedMessage,
                        onDeleteQueuedMessage = onDeleteQueuedMessage,
                    )
                }
            }
        }
    }

    LazyColumn(state = listState, modifier = Modifier.fillMaxSize().then(if (onDismissKeyboard != null) Modifier.pointerInput(onDismissKeyboard) { detectTapGestures(onTap = { onDismissKeyboard() }) } else Modifier), contentPadding = PaddingValues(start = hPad, end = hPad, top = 12.dp, bottom = bottomContentPadding), verticalArrangement = Arrangement.spacedBy(CHAT_GAP_TIGHT), horizontalAlignment = Alignment.CenterHorizontally) {
        if (plan.messagesIsEmpty) {
            item(key = "empty_state", contentType = "empty_state") {
                if (isSyncingMessages) { if (showSyncIndicator) { Row(modifier = Modifier .widthIn(max = ChatThreadMaxWidth) .fillMaxWidth() .padding(top = 80.dp, bottom = 20.dp), horizontalArrangement = Arrangement.Center, verticalAlignment = Alignment.CenterVertically) { CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 1.8.dp, color = p.mute.copy(alpha = 0.78f)); Spacer(Modifier.size(6.dp)); Text(text = store.t("loading"), color = p.mute.copy(alpha = 0.78f), fontSize = PebbleFont.caption, textAlign = TextAlign.Center) } } else { Spacer(Modifier.height(1.dp)) } } else {
                    Column(modifier = Modifier .widthIn(max = ChatThreadMaxWidth) .fillMaxWidth() .padding(top = 40.dp, bottom = 20.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(10.dp)) { BotAvatar(id = botId, size = 72.dp, index = index, avatar = bot?.avatar, color = bot?.color, interactive = true); Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) { Text(botName, color = p.text, fontSize = PebbleFont.hero, fontWeight = FontWeight.Bold); val heroTag = bot?.trimmedTag.orEmpty(); if (heroTag.isNotEmpty()) { BotTagBadge(tag = heroTag) } }; Text(text = bot?.description?.takeIf { it.isNotEmpty() } ?: store.t("emptyChatHint"), color = p.text2, fontSize = PebbleFont.body, textAlign = TextAlign.Center) }
                }
            }
        } else if (isLoadingOlder) {
            item(key = "loading_older", contentType = "loading_older") {
                Row(
                    modifier = Modifier.widthIn(max = ChatThreadMaxWidth).fillMaxWidth().padding(vertical = 8.dp),
                    horizontalArrangement = Arrangement.Center,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 1.8.dp, color = p.mute)
                    Spacer(Modifier.size(8.dp))
                    Text(text = loadingOlderLabel, color = p.mute, fontSize = PebbleFont.caption)
                }
            }
        }
        itemsIndexed(items = plan.beforeSegments, key = { _, seg -> seg.id }, contentType = { _, seg -> seg.contentType }) { idx, segment ->
            RenderSegment(
                segment = segment,
                prevSegment = if (idx > 0) plan.beforeSegments[idx - 1] else null,
                isFirstInStream = idx == 0,
            )
        }
        if (plan.hasMidLiveIndicator) {
            if (plan.hasInlineLive) {
                item(key = "busy_indicator", contentType = "live_turn") {
                    Box(modifier = Modifier .widthIn(max = ChatThreadMaxWidth) .fillMaxWidth() .padding(top = liveTurnExtraTopDp, bottom = 2.dp), contentAlignment = Alignment.CenterStart) {
                        LiveTurnSlot(store = store, botId = botId, bot = bot, index = index, waiting = plan.waitingHuman, showThinking = showThinkingFlag, inSidebar = inDesktopSidebar, compact = compact)
                    }
                }
            } else {
                item(key = "busy_indicator", contentType = "busy_fallback") {
                    Row(modifier = Modifier .widthIn(max = ChatThreadMaxWidth) .fillMaxWidth() .padding(top = liveTurnExtraTopDp, bottom = 2.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        val tool = store.tools[botId].orEmpty()
                        BotAvatar(id = botId, size = 24.dp, index = index, avatar = bot?.avatar, color = bot?.color, showBusyDot = false, mood = pebbleMoodFor(tool, "", plan.waitingHuman))
                        Text(text = if (tool.isNotEmpty()) { store.t("callingTool", mapOf("tool" to tool)) } else { store.t("processing") }, color = p.busyInk, fontSize = PebbleFont.body)
                    }
                }
            }
        }
        if (plan.afterSegments.isNotEmpty()) {
            itemsIndexed(items = plan.afterSegments, key = { _, seg -> seg.id }, contentType = { _, seg -> seg.contentType }) { idx, segment ->
                RenderSegment(
                    segment = segment,
                    prevSegment = if (idx > 0) plan.afterSegments[idx - 1] else null,
                    isFirstInStream = idx == 0 && !plan.hasMidLiveIndicator && plan.beforeSegments.isEmpty(),
                )
            }
        }
        if (plan.isCompacting) {
            item(key = "compacting_indicator", contentType = "compacting") {
                Row(modifier = Modifier .widthIn(max = ChatThreadMaxWidth) .fillMaxWidth() .padding(top = liveTurnExtraTopDp, bottom = 2.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    BotAvatar(id = botId, size = 24.dp, index = index, avatar = bot?.avatar, color = bot?.color, busy = true)
                    Text(text = store.t("ctxCompactingStatus"), color = p.busyInk, fontSize = PebbleFont.body)
                }
            }
        } else if (plan.hasInlineLive && plan.liveInsertIdx >= timelineEntries.size) {
            item(key = "busy_indicator", contentType = "live_turn") {
                Box(modifier = Modifier .widthIn(max = ChatThreadMaxWidth) .fillMaxWidth() .padding(top = liveTurnExtraTopDp, bottom = 2.dp), contentAlignment = Alignment.CenterStart) {
                    LiveTurnSlot(store = store, botId = botId, bot = bot, index = index, waiting = plan.waitingHuman, showThinking = showThinkingFlag, inSidebar = inDesktopSidebar, compact = compact)
                }
            }
        } else if (plan.hasInlineFallbackBusy && plan.liveInsertIdx >= timelineEntries.size) {
            item(key = "busy_indicator", contentType = "busy_fallback") {
                Row(modifier = Modifier .widthIn(max = ChatThreadMaxWidth) .fillMaxWidth() .padding(top = liveTurnExtraTopDp, bottom = 2.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    val tool = store.tools[botId].orEmpty()
                    BotAvatar(id = botId, size = 24.dp, index = index, avatar = bot?.avatar, color = bot?.color, showBusyDot = false, mood = pebbleMoodFor(tool, "", plan.waitingHuman))
                    Text(text = if (tool.isNotEmpty()) { store.t("callingTool", mapOf("tool" to tool)) } else { store.t("processing") }, color = p.busyInk, fontSize = PebbleFont.body)
                }
            }
        }
        if (plan.trailingSegments.isNotEmpty()) {
            itemsIndexed(items = plan.trailingSegments, key = { _, seg -> seg.id }, contentType = { _, seg -> seg.contentType }) { idx, segment ->
                RenderSegment(
                    segment = segment,
                    prevSegment = if (idx > 0) plan.trailingSegments[idx - 1] else null,
                    isFirstInStream = false,
                )
            }
        }
        val inlineUpgrade = store.updateStatus?.takeIf { it.isApplying && it.approvalBotId == botId }
        if (inlineUpgrade != null) {
            item(key = "upgrade_inline_status", contentType = "upgrade_inline") {
                Box(
                    modifier = Modifier.widthIn(max = ChatThreadMaxWidth).fillMaxWidth(),
                    contentAlignment = Alignment.CenterStart,
                ) {
                    UpgradeInlineStatusCardView(store = store, status = inlineUpgrade)
                }
            }
        }
        if (plan.revealedQueue.hasVisible || plan.botWakeups.isNotEmpty()) { item(key = "queued_bubbles", contentType = "queued") { Box(modifier = Modifier.widthIn(max = ChatThreadMaxWidth).fillMaxWidth()) { QueuedTray(store = store, items = plan.userQueuedItems, queuedCount = plan.userQueuedCount, queueHeld = plan.queueHeld, running = bot?.isBusy == true || bot?.compacting == true, supportsSteer = bot?.supportsSteer == true, pal = pal, inSidebar = inDesktopSidebar, compact = compact, wakeups = plan.botWakeups, onFireWakeupNow = { id -> store.fireWakeupNow(id, "bot", botId) }, onCancelWakeup = { id -> store.cancelWakeup(id, "bot", botId) }, onResume = { store.resumeBotQueue(botId) }, onSteerItem = { itemId -> store.steerBotQueueItem(botId, itemId) }, onEditItem = { itemId, text -> store.updateBotQueueItem(botId, itemId, text) }, onDeleteItem = { itemId -> store.deleteBotQueueItem(botId, itemId) }, onError = onQueueError, revealedOverride = plan.revealedQueue) } } }
        if (isLoadingNewer) {
            item(key = "loading_newer", contentType = "loading_newer") {
                Row(
                    modifier = Modifier.widthIn(max = ChatThreadMaxWidth).fillMaxWidth().padding(vertical = 8.dp),
                    horizontalArrangement = Arrangement.Center,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 1.8.dp, color = p.mute)
                    Spacer(Modifier.size(8.dp))
                    Text(text = loadingNewerLabel, color = p.mute, fontSize = PebbleFont.caption)
                }
            }
        }
        if (sendErr.isNotEmpty()) { item(key = "send_err", contentType = "send_err") { Box(modifier = Modifier.widthIn(max = ChatThreadMaxWidth).fillMaxWidth()) { StatusTextBanner(text = sendErr, error = true) } } }
        item(key = "bottom_pad", contentType = "spacer") { Spacer(Modifier.height(4.dp)) }
    }
}
@Composable
private fun TimelineOverlayRow(
    overlay: TimelineAnchoredOverlay,
    store: PebbleStore,
    botId: String,
    pal: BotAccent,
    inDesktopSidebar: Boolean,
    onOpenStageRef: (ai.pebble.android.data.StageRef) -> Unit,
    onOpenDesktop: ((String, String?) -> Unit)? = null,
    modifier: Modifier = Modifier,
) {
    val rowModifier = modifier.widthIn(max = ChatThreadMaxWidth).fillMaxWidth()
    when (overlay) {
        is TimelineAnchoredOverlay.Task -> Box(modifier = rowModifier, contentAlignment = Alignment.CenterStart) { SubBotTimelineCard(store = store, botId = botId, task = overlay.task, inSidebar = inDesktopSidebar, onOpenStageRef = onOpenStageRef, onOpenDesktop = onOpenDesktop) }
        is TimelineAnchoredOverlay.Approval -> Box(modifier = rowModifier, contentAlignment = Alignment.CenterStart) { ApprovalCardView(store = store, approval = overlay.approval, pal = pal) }
        is TimelineAnchoredOverlay.Question -> Box(modifier = rowModifier, contentAlignment = Alignment.CenterStart) { QuestionCardView(store = store, question = overlay.question, pal = pal) }
        is TimelineAnchoredOverlay.Secret -> Box(modifier = rowModifier, contentAlignment = Alignment.CenterStart) { SecretRequestCardView(store = store, request = overlay.secret, showTaskOrigin = true, inSidebar = inDesktopSidebar, onOpenStageRef = onOpenStageRef) }
    }
}
internal sealed class TimelineAnchoredOverlay(val key: String, val contentType: String, val createdAt: String?) {
    var cachedEpochMs: Long = 0L
    var hasCachedEpochMs: Boolean = false
    class Task(val task: ai.pebble.android.data.BotTask) : TimelineAnchoredOverlay("live_task_${task.id}", "live_task", task.createdAt)
    class Approval(val approval: ai.pebble.android.data.PendingApproval) : TimelineAnchoredOverlay("apr_${approval.id}", "approval", approval.createdAt)
    class Question(val question: ai.pebble.android.data.PendingQuestion) : TimelineAnchoredOverlay("q_${question.id}", "question", question.createdAt)
    class Secret(val secret: ai.pebble.android.data.PendingSecretRequest) : TimelineAnchoredOverlay("sec_${secret.id}", "secret", secret.createdAt)
}
internal data class TimelineOverlayPlan(
    val byRowIndex: Map<Int, List<TimelineAnchoredOverlay>>,
    val trailing: List<TimelineAnchoredOverlay>,
)
private val EMPTY_TIMELINE_OVERLAY_PLAN = TimelineOverlayPlan(emptyMap(), emptyList())
private val TIMELINE_OVERLAY_COMPARATOR = Comparator<TimelineAnchoredOverlay> { a, b ->
    val tsCmp = when {
        a.hasCachedEpochMs && b.hasCachedEpochMs -> a.cachedEpochMs.compareTo(b.cachedEpochMs)
        a.hasCachedEpochMs != b.hasCachedEpochMs -> if (a.hasCachedEpochMs) -1 else 1
        else -> 0
    }
    if (tsCmp != 0) tsCmp else a.key.compareTo(b.key)
}
internal fun findTimelineOverlayInsertIndex(entries: List<TimelineEntry>, overlayCreatedAt: String?): Int {
    val total = entries.size
    val overlayMs = parseIsoInstant(overlayCreatedAt)?.toEpochMilli() ?: return total
    if (total == 0) return 0
    var sawAnyDate = false
    for (idx in total - 1 downTo 0) {
        val entryMs = parseIsoInstant(entries[idx].createdAt)?.toEpochMilli() ?: continue
        sawAnyDate = true
        if (entryMs <= overlayMs) return idx + 1
    }
    return if (sawAnyDate) 0 else total
}
internal fun groupTimelineOverlays(
    entries: List<TimelineEntry>,
    tasks: List<ai.pebble.android.data.BotTask>,
    approvals: List<ai.pebble.android.data.PendingApproval>,
    questions: List<ai.pebble.android.data.PendingQuestion>,
    secrets: List<ai.pebble.android.data.PendingSecretRequest>,
): TimelineOverlayPlan {
    val candidateCount = tasks.size + approvals.size + questions.size + secrets.size
    if (candidateCount == 0) return EMPTY_TIMELINE_OVERLAY_PLAN
    val total = entries.size
    val candidates = ArrayList<TimelineAnchoredOverlay>(candidateCount)
    tasks.forEach { candidates.add(TimelineAnchoredOverlay.Task(it)) }
    approvals.forEach { candidates.add(TimelineAnchoredOverlay.Approval(it)) }
    questions.forEach { candidates.add(TimelineAnchoredOverlay.Question(it)) }
    secrets.forEach { candidates.add(TimelineAnchoredOverlay.Secret(it)) }
    val entryState = ByteArray(total)
    val entryMs = LongArray(total)
    var minValidMs = Long.MAX_VALUE
    var scannedAll = false
    var anyEntryHasDate = false
    val byRow = LinkedHashMap<Int, MutableList<TimelineAnchoredOverlay>>()
    val trailing = ArrayList<TimelineAnchoredOverlay>()
    for (item in candidates) {
        val parsed = parseIsoInstant(item.createdAt)
        val slot: Int
        if (parsed != null) {
            val ms = parsed.toEpochMilli()
            item.cachedEpochMs = ms
            item.hasCachedEpochMs = true
            if (total == 0) {
                slot = 0
            } else if (scannedAll && (!anyEntryHasDate || ms < minValidMs)) {
                slot = if (anyEntryHasDate) 0 else total
            } else {
                var sawAnyDate = false
                var foundSlot = -1
                var minSeen = Long.MAX_VALUE
                for (idx in total - 1 downTo 0) {
                    var state = entryState[idx]
                    if (state == 0.toByte()) {
                        val entryParsed = parseIsoInstant(entries[idx].createdAt)
                        if (entryParsed != null) {
                            entryMs[idx] = entryParsed.toEpochMilli()
                            state = 2
                        } else {
                            state = 1
                        }
                        entryState[idx] = state
                    }
                    if (state != 2.toByte()) continue
                    sawAnyDate = true
                    val ems = entryMs[idx]
                    if (ems < minSeen) minSeen = ems
                    if (ems <= ms) {
                        foundSlot = idx + 1
                        break
                    }
                }
                if (foundSlot >= 0) {
                    slot = foundSlot
                } else {
                    scannedAll = true
                    anyEntryHasDate = sawAnyDate
                    if (sawAnyDate) minValidMs = minSeen
                    slot = if (sawAnyDate) 0 else total
                }
            }
        } else {
            slot = total
        }
        if (slot >= total) {
            trailing.add(item)
        } else {
            byRow.getOrPut(slot) { ArrayList() }.add(item)
        }
    }
    byRow.values.forEach { if (it.size > 1) it.sortWith(TIMELINE_OVERLAY_COMPARATOR) }
    if (trailing.size > 1) trailing.sortWith(TIMELINE_OVERLAY_COMPARATOR)
    return TimelineOverlayPlan(byRowIndex = byRow, trailing = trailing)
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
private fun shouldShowStamp(cur: String?, prev: String?): Boolean { if (prev == null) return true; val a = parseIsoInstant(cur) ?: return false; val b = parseIsoInstant(prev) ?: return false; return Duration.between(b, a).seconds > 300 }
