package ai.pebble.android.data

import androidx.compose.runtime.Immutable
import kotlinx.serialization.Serializable

const val CAP_CHAT_MESSAGE_PAGINATION = "chat.message_pagination"
const val CAP_CHAT_READ_SYNC = "chat.read_sync"
const val CAP_CHAT_GLOBAL_SEARCH = "chat.global_search"

const val DEFAULT_MESSAGE_PAGE_SIZE = 50
const val DEFAULT_AROUND_WINDOW_HALF = 30
const val PRESENCE_HEARTBEAT_INTERVAL_MS = 20_000L
const val READ_REPORT_DEBOUNCE_MS = 350L
const val GLOBAL_SEARCH_DEBOUNCE_MS = 250L

@Immutable
@Serializable
data class BotReadPayload(
    val botId: String = "",
    val lastReadAt: String? = null,
    val lastReadMsgId: String? = null,
    val firstUnreadMsgId: String? = null,
    val unreadCount: Int = 0,
    val manualUnread: Boolean = false,
)

@Immutable
data class BotUnreadState(
    val unreadCount: Int = 0,
    val lastReadAt: String = "",
    val lastReadMsgId: String = "",
    val firstUnreadMsgId: String = "",
    val manualUnread: Boolean = false,
) {
    val hasUnread: Boolean
        get() = unreadCount > 0 || manualUnread

    val effectiveBadgeCount: Int
        get() = when {
            unreadCount > 0 -> unreadCount
            manualUnread -> 1
            else -> 0
        }
}

@Immutable
data class MessageWindowState(
    val hasMoreBefore: Boolean = false,
    val hasMoreAfter: Boolean = false,
    val loadingOlder: Boolean = false,
    val loadingNewer: Boolean = false,
    val loadingAround: Boolean = false,
) {
    val isDetachedFromLatest: Boolean
        get() = hasMoreAfter
}

internal fun clearMessageWindowLoading(
    window: MessageWindowState?,
    older: Boolean = false,
    newer: Boolean = false,
    around: Boolean = false,
): MessageWindowState? {
    if (window == null) return null
    val nextOlder = if (older) false else window.loadingOlder
    val nextNewer = if (newer) false else window.loadingNewer
    val nextAround = if (around) false else window.loadingAround
    if (nextOlder == window.loadingOlder && nextNewer == window.loadingNewer && nextAround == window.loadingAround) {
        return window
    }
    return window.copy(
        loadingOlder = nextOlder,
        loadingNewer = nextNewer,
        loadingAround = nextAround,
    )
}

@Immutable
data class PresenceSnapshot(
    val activeBotId: String = "",
    val focused: Boolean = false,
)

internal fun buildMessagePagePath(
    botId: String,
    limit: Int? = null,
    beforeId: String? = null,
    afterId: String? = null,
    direction: String? = null,
    aroundId: String? = null,
    before: Int? = null,
    after: Int? = null,
): String {
    val params = ArrayList<String>(6)
    if (limit != null && limit > 0) params.add("limit=$limit")
    beforeId?.trim()?.takeIf { it.isNotEmpty() }?.let { params.add("beforeId=${encodeURIComponent(it)}") }
    afterId?.trim()?.takeIf { it.isNotEmpty() }?.let { params.add("afterId=${encodeURIComponent(it)}") }
    direction?.trim()?.takeIf { it.isNotEmpty() }?.let { params.add("direction=${encodeURIComponent(it)}") }
    aroundId?.trim()?.takeIf { it.isNotEmpty() }?.let { params.add("aroundId=${encodeURIComponent(it)}") }
    if (before != null && before > 0) params.add("before=$before")
    if (after != null && after > 0) params.add("after=$after")
    val qs = if (params.isEmpty()) "" else "?" + params.joinToString("&")
    return "/api/bots/${encodeURIComponent(botId)}/messages$qs"
}

internal fun globalSearchMessagesPath(
    query: String,
    botId: String? = null,
    before: String? = null,
    limit: Int = 20,
    maxChars: Int = 140,
): String {
    val params = ArrayList<String>(5)
    params.add("q=${encodeURIComponent(query.trim())}")
    botId?.trim()?.takeIf { it.isNotEmpty() }?.let { params.add("botId=${encodeURIComponent(it)}") }
    before?.trim()?.takeIf { it.isNotEmpty() }?.let { params.add("before=${encodeURIComponent(it)}") }
    if (limit > 0) params.add("limit=$limit")
    if (maxChars > 0) params.add("maxChars=$maxChars")
    return "/api/search/messages?" + params.joinToString("&")
}

internal fun buildEventsStreamPath(lastEventId: String, clientId: String): String {
    val params = ArrayList<String>(2)
    val cleanSince = lastEventId.trim()
    val cleanClient = clientId.trim()
    if (cleanSince.isNotEmpty()) params.add("since=${encodeURIComponent(cleanSince)}")
    if (cleanClient.isNotEmpty()) params.add("clientId=${encodeURIComponent(cleanClient)}")
    return if (params.isEmpty()) "/api/events" else "/api/events?" + params.joinToString("&")
}

internal fun prependOlderMessages(
    existing: List<ChatMessage>,
    older: List<ChatMessage>,
): List<ChatMessage> {
    if (older.isEmpty()) return existing
    if (existing.isEmpty()) return older
    val existingIds = HashSet<String>(maxOf(16, existing.size * 2))
    for (m in existing) {
        if (m.id.isNotEmpty()) existingIds.add(m.id)
    }
    val prefix = ArrayList<ChatMessage>(older.size)
    val seenOlder = HashSet<String>(maxOf(16, older.size * 2))
    for (m in older) {
        if (m.id.isNotEmpty()) {
            if (m.id in existingIds || !seenOlder.add(m.id)) continue
        }
        prefix.add(m)
    }
    if (prefix.isEmpty()) return existing
    return ArrayList<ChatMessage>(prefix.size + existing.size).apply {
        addAll(prefix)
        addAll(existing)
    }
}

internal fun appendNewerMessages(
    existing: List<ChatMessage>,
    newer: List<ChatMessage>,
): List<ChatMessage> {
    if (newer.isEmpty()) return existing
    if (existing.isEmpty()) return newer
    val existingIds = HashSet<String>(maxOf(16, existing.size * 2))
    for (m in existing) {
        if (m.id.isNotEmpty()) existingIds.add(m.id)
    }
    val suffix = ArrayList<ChatMessage>(newer.size)
    val seenNewer = HashSet<String>(maxOf(16, newer.size * 2))
    for (m in newer) {
        if (m.id.isNotEmpty()) {
            if (m.id in existingIds || !seenNewer.add(m.id)) continue
        }
        suffix.add(m)
    }
    if (suffix.isEmpty()) return existing
    return ArrayList<ChatMessage>(existing.size + suffix.size).apply {
        addAll(existing)
        addAll(suffix)
    }
}

internal fun preserveLoadedOlderPrefix(
    existing: List<ChatMessage>,
    latestWindow: List<ChatMessage>,
    wasDetachedFromLatest: Boolean,
): Pair<List<ChatMessage>, Boolean> {
    if (wasDetachedFromLatest || existing.isEmpty() || latestWindow.isEmpty()) {
        return latestWindow to false
    }
    val firstLatestDurableId = latestWindow.firstOrNull { it.id.isNotEmpty() && !isSyntheticLocalMessage(it) }?.id
        ?: return latestWindow to false
    val overlapIdx = existing.indexOfFirst { it.id == firstLatestDurableId }
    if (overlapIdx <= 0) return latestWindow to false
    val latestIds = HashSet<String>(maxOf(16, latestWindow.size * 2))
    for (m in latestWindow) {
        if (m.id.isNotEmpty()) latestIds.add(m.id)
    }
    val prefix = ArrayList<ChatMessage>(overlapIdx)
    for (i in 0 until overlapIdx) {
        val m = existing[i]
        if (m.id.isNotEmpty() && m.id in latestIds) continue
        if (isSyntheticLocalMessage(m)) continue
        prefix.add(m)
    }
    if (prefix.isEmpty()) return latestWindow to false
    val combined = ArrayList<ChatMessage>(prefix.size + latestWindow.size).apply {
        addAll(prefix)
        addAll(latestWindow)
    }
    return combined to true
}

internal fun oldestDurableMessageId(messages: List<ChatMessage>): String? =
    messages.firstOrNull { it.id.isNotEmpty() && !isSyntheticLocalMessage(it) }?.id

internal fun newestDurableMessageId(messages: List<ChatMessage>): String? =
    messages.lastOrNull { it.id.isNotEmpty() && !isSyntheticLocalMessage(it) }?.id

internal fun shouldSuppressLiveAppend(window: MessageWindowState?): Boolean =
    window?.hasMoreAfter == true

internal fun shouldLoadOlderOnScroll(
    firstVisibleIndex: Int,
    totalItemCount: Int,
    window: MessageWindowState?,
    supportsPagination: Boolean,
    didInitialScroll: Boolean,
): Boolean {
    if (!supportsPagination || !didInitialScroll || totalItemCount <= 0) return false
    val w = window ?: return false
    if (!w.hasMoreBefore || w.loadingOlder || w.loadingAround) return false
    return firstVisibleIndex <= 3
}

internal fun shouldLoadNewerOnScroll(
    lastVisibleIndex: Int,
    totalItemCount: Int,
    window: MessageWindowState?,
    supportsPagination: Boolean,
    didInitialScroll: Boolean,
): Boolean {
    if (!supportsPagination || !didInitialScroll || totalItemCount <= 0) return false
    val w = window ?: return false
    if (!w.hasMoreAfter || w.loadingNewer || w.loadingAround) return false
    return lastVisibleIndex >= totalItemCount - 4
}

internal fun unreadStateFromBotStatus(bot: BotStatus): BotUnreadState = BotUnreadState(
    unreadCount = bot.unreadCount.coerceAtLeast(0),
    lastReadAt = bot.lastReadAt.orEmpty().trim(),
    lastReadMsgId = bot.lastReadMsgId.orEmpty().trim(),
    firstUnreadMsgId = bot.firstUnreadMsgId.orEmpty().trim(),
    manualUnread = bot.manualUnread,
)

internal fun unreadStateFromPayload(payload: BotReadPayload): BotUnreadState = BotUnreadState(
    unreadCount = payload.unreadCount.coerceAtLeast(0),
    lastReadAt = payload.lastReadAt.orEmpty().trim(),
    lastReadMsgId = payload.lastReadMsgId.orEmpty().trim(),
    firstUnreadMsgId = payload.firstUnreadMsgId.orEmpty().trim(),
    manualUnread = payload.manualUnread,
)

internal fun applyBotReadPayloadToStatus(bot: BotStatus, payload: BotReadPayload): BotStatus =
    bot.copy(
        unreadCount = payload.unreadCount.coerceAtLeast(0),
        lastReadAt = payload.lastReadAt,
        lastReadMsgId = payload.lastReadMsgId,
        firstUnreadMsgId = payload.firstUnreadMsgId,
        manualUnread = payload.manualUnread,
    )

internal fun isVisibleUnreadRole(role: String): Boolean =
    role == "assistant" || role == "stage" || role == "card" || role == "bot_in" || role == "bot_out"

private val ISO_UTC_REGEX = Regex("""^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(?:\.(\d+))?[Zz]$""")

internal fun normalizeComparableUtcTimestamp(raw: String?): String {
    val s = raw.orEmpty().trim()
    if (s.isEmpty()) return ""
    val m = ISO_UTC_REGEX.matchEntire(s)
    if (m != null) {
        val base = m.groupValues[1]
        val rawFrac = m.groupValues[2]
        val frac9 = if (rawFrac.length >= 9) rawFrac.substring(0, 9) else rawFrac.padEnd(9, '0')
        return "$base.${frac9}Z"
    }
    val inst = parseIsoInstant(s)
    if (inst != null) {
        val base = inst.truncatedTo(java.time.temporal.ChronoUnit.SECONDS).toString().removeSuffix("Z")
        val nanos = inst.nano.toString().padStart(9, '0')
        return "$base.${nanos}Z"
    }
    return s
}

internal fun isMessageCoveredByReadCursor(
    msg: ChatMessage,
    readState: BotUnreadState?,
): Boolean {
    if (readState == null) return false
    val msgId = msg.id.trim()
    val lastReadMsgId = readState.lastReadMsgId.trim()
    if (msgId.isNotEmpty() && lastReadMsgId.isNotEmpty() && msgId == lastReadMsgId) return true
    val lastReadAt = normalizeComparableUtcTimestamp(readState.lastReadAt)
    val msgAt = normalizeComparableUtcTimestamp(msg.createdAt)
    if (lastReadAt.isEmpty() || msgAt.isEmpty()) return false
    if (msgAt < lastReadAt) return true
    if (msgAt == lastReadAt) {
        return lastReadMsgId.isEmpty() || msgId <= lastReadMsgId
    }
    return false
}

internal fun applyIncomingMessageToReadState(
    current: BotUnreadState?,
    msg: ChatMessage,
): BotUnreadState {
    val cur = current ?: BotUnreadState()
    if (isSyntheticLocalMessage(msg) || !isVisibleUnreadRole(msg.role)) return cur
    if (isMessageCoveredByReadCursor(msg, cur)) return cur
    val nextUnread = (cur.unreadCount + 1).coerceAtMost(100)
    val firstId = cur.firstUnreadMsgId.ifEmpty { msg.id }
    return cur.copy(unreadCount = nextUnread, firstUnreadMsgId = firstId)
}

internal fun resolveFirstUnreadMessageId(
    unreadState: BotUnreadState?,
    messages: List<ChatMessage>,
): String? {
    val st = unreadState ?: return null
    if (st.unreadCount <= 0) return null
    val explicit = st.firstUnreadMsgId.trim()
    if (explicit.isNotEmpty() && messages.any { it.id == explicit }) {
        return explicit
    }
    if (messages.isEmpty()) return explicit.ifEmpty { null }
    val lastReadId = st.lastReadMsgId.trim()
    if (lastReadId.isNotEmpty()) {
        val lastReadIdx = messages.indexOfLast { it.id == lastReadId }
        if (lastReadIdx >= 0) {
            for (i in (lastReadIdx + 1) until messages.size) {
                val m = messages[i]
                if (m.id.isNotEmpty() && !isSyntheticLocalMessage(m) && isVisibleUnreadRole(m.role)) {
                    return m.id
                }
            }
            return null
        }
    }
    val lastReadAt = st.lastReadAt.trim()
    if (lastReadAt.isNotEmpty()) {
        val lastReadInst = parseIsoInstant(lastReadAt)
        for (m in messages) {
            if (m.id.isEmpty() || isSyntheticLocalMessage(m) || !isVisibleUnreadRole(m.role)) continue
            val mInst = parseIsoInstant(m.createdAt)
            if (lastReadInst != null && mInst != null) {
                if (mInst.isAfter(lastReadInst)) return m.id
            } else if (!m.createdAt.isNullOrBlank() && m.createdAt > lastReadAt) {
                return m.id
            }
        }
    }
    return explicit.ifEmpty { null }
}

internal fun shouldReportReadCursor(
    botId: String,
    candidateMsgId: String?,
    lastReportedMsgId: String?,
    unreadState: BotUnreadState?,
    window: MessageWindowState?,
    isNearBottom: Boolean,
    awayFromLatest: Boolean,
    inForeground: Boolean,
): Boolean {
    if (botId.isBlank() || !inForeground || !isNearBottom || awayFromLatest) return false
    if (window?.hasMoreAfter == true) return false
    val hasServerUnread = unreadState?.hasUnread == true
    val cleanCandidate = candidateMsgId?.trim().orEmpty()
    if (cleanCandidate.isEmpty()) return hasServerUnread
    if (!hasServerUnread && cleanCandidate == lastReportedMsgId) return false
    if (!hasServerUnread && cleanCandidate == unreadState?.lastReadMsgId?.trim().orEmpty()) return false
    return true
}

internal fun computeDesiredPresence(
    isConnected: Boolean,
    inForeground: Boolean,
    activeChatBotId: String?,
): PresenceSnapshot {
    val cleanBot = activeChatBotId?.trim().orEmpty()
    val focused = isConnected && inForeground && cleanBot.isNotEmpty()
    return PresenceSnapshot(
        activeBotId = if (focused) cleanBot else "",
        focused = focused,
    )
}

internal fun shouldSendPresenceUpdate(
    desired: PresenceSnapshot,
    lastSent: PresenceSnapshot?,
    isHeartbeat: Boolean = false,
): Boolean {
    if (isHeartbeat) return desired.focused && desired.activeBotId.isNotEmpty()
    if (lastSent == null) return desired.focused
    return desired != lastSent
}
