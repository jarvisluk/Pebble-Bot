package ai.pebble.android.ui.chat
import androidx.compose.runtime.Immutable
import ai.pebble.android.data.ChatMessage; import ai.pebble.android.data.HistoryHit; internal const val CHAT_SEARCH_DEBOUNCE_MS = 250L
@Immutable internal data class ChatSearchHit(val hit: HistoryHit, val entryIndex: Int?) { val loaded: Boolean get() = entryIndex != null }
@Immutable internal data class ChatSearchPosition(val index: Int, val total: Int) {
    val label: String get() = "$index/$total"
}
@Immutable internal data class TimelineEntryIndices(val byMessageId: Map<String, Int>, val byEntryKey: Map<String, Int>)
internal fun buildTimelineEntryIndices(entries: List<TimelineEntry>): TimelineEntryIndices { val cap = (entries.size * 2).coerceAtLeast(4); val byMessageId = HashMap<String, Int>(cap); val byEntryKey = HashMap<String, Int>(cap); entries.forEachIndexed { i, entry -> byEntryKey[entry.id] = i; when (entry) { is TimelineEntry.Message -> if (entry.msg.id.isNotEmpty()) byMessageId[entry.msg.id] = i; is TimelineEntry.Collab -> entry.items.forEach { m -> if (m.id.isNotEmpty()) byMessageId[m.id] = i } } }; return TimelineEntryIndices(byMessageId = byMessageId, byEntryKey = byEntryKey) }
internal fun timelineIndexByMessageId(entries: List<TimelineEntry>): Map<String, Int> { val out = HashMap<String, Int>(entries.size * 2); entries.forEachIndexed { i, entry -> when (entry) { is TimelineEntry.Message -> if (entry.msg.id.isNotEmpty()) out[entry.msg.id] = i; is TimelineEntry.Collab -> entry.items.forEach { m -> if (m.id.isNotEmpty()) out[m.id] = i } } }; return out }; internal fun annotateHits(hits: List<HistoryHit>, indexById: Map<String, Int>): List<ChatSearchHit> = hits.map { ChatSearchHit(it, indexById[it.messageId]) }; internal fun stepHit(hits: List<ChatSearchHit>, current: Int, older: Boolean, allowRemoteJump: Boolean = false): Int { val step = if (older) 1 else -1; var i = if (current < 0) (if (older) -1 else hits.size) else current; while (true) { i += step; if (i < 0 || i >= hits.size) { return if (current >= 0 && (allowRemoteJump || hits.getOrNull(current)?.loaded == true)) current else -1 }; if (allowRemoteJump || hits[i].loaded) return i } }
internal fun hitPosition(hits: List<ChatSearchHit>, current: Int, allowRemoteJump: Boolean = false): ChatSearchPosition { var total = 0; var index = 0; hits.forEachIndexed { i, h -> if (!allowRemoteJump && !h.loaded) return@forEachIndexed; total += 1; if (i == current) index = total }; return ChatSearchPosition(index, total) }
internal fun highlightRanges(text: String, query: String): List<IntRange> {
    val q = query.trim()
    val qLen = q.length
    val tLen = text.length
    if (qLen == 0 || tLen < qLen) return emptyList()
    var isAscii = true
    for (i in 0 until qLen) {
        if (q[i].code >= 128) {
            isAscii = false
            break
        }
    }
    if (!isAscii) {
        val out = ArrayList<IntRange>(4)
        var pos = 0
        val limit = tLen - qLen
        while (pos <= limit) {
            val idx = text.indexOf(q, startIndex = pos, ignoreCase = true)
            if (idx < 0) break
            out.add(idx until idx + qLen)
            pos = idx + qLen
        }
        return out
    }
    val lower = CharArray(qLen) { idx ->
        val c = q[idx]
        if (c in 'A'..'Z') (c.code + 32).toChar() else c
    }
    val firstLower = lower[0]
    val firstUpper = if (firstLower in 'a'..'z') (firstLower.code - 32).toChar() else firstLower
    val limit = tLen - qLen
    var out: ArrayList<IntRange>? = null
    var pos = 0
    while (pos <= limit) {
        val tc = text[pos]
        if (tc == firstLower || tc == firstUpper) {
            var k = 1
            while (k < qLen) {
                var c = text[pos + k]
                if (c in 'A'..'Z') c = (c.code + 32).toChar()
                if (c != lower[k]) break
                k += 1
            }
            if (k == qLen) {
                val list = out ?: ArrayList<IntRange>(4).also { out = it }
                list.add(pos until pos + qLen)
                pos += qLen
                continue
            }
        }
        pos += 1
    }
    return out ?: emptyList()
}
internal fun searchHitPeerId(hit: HistoryHit): String? {
    val raw = when (hit.role) {
        "bot_in" -> hit.from
        "bot_out" -> hit.to
        else -> null
    } ?: return null
    return raw.removePrefix("bot:").takeIf { it.isNotEmpty() }
}
internal fun countNewSince(baseline: Set<String>?, messages: List<ChatMessage>, liveIds: Set<String>? = null): Int { if (baseline == null) return 0; var n = 0; for (m in messages) { if (m.id.isEmpty() || m.id in baseline) continue; if (liveIds != null && m.id !in liveIds) continue; if (m.role == "context_rotation" || m.role == "internal") continue; n += 1 }; return n }; internal fun lazyIndexForEntry(entryIndex: Int, liveInsertIdx: Int?, entryCount: Int, topOffset: Int = 0): Int = topOffset + if (liveInsertIdx != null && liveInsertIdx < entryCount && entryIndex >= liveInsertIdx) entryIndex + 1 else entryIndex
internal fun isChatTailKey(key: Any?): Boolean {
    val k = key as? String ?: return false; return k == "bottom_pad" || k == "sync_indicator" || k == "send_err" || k == "busy_indicator" || k == "compacting_indicator" ||
        k.startsWith("departing_") || k.startsWith("apr_") || k.startsWith("q_")
}
internal inline fun entriesBelowViewportIndexed(visibleCount: Int, keyAt: (Int) -> Any?, entryIndexByKey: Map<String, Int>, lastEntryIndex: Int): Int {
    if (lastEntryIndex < 0 || visibleCount <= 0) return 0
    var maxIdx = -1
    for (i in 0 until visibleCount) {
        val key = keyAt(i)
        if (isChatTailKey(key)) return 0
        val idx = (key as? String)?.let { entryIndexByKey[it] } ?: continue
        if (idx > maxIdx) maxIdx = idx
    }
    if (maxIdx < 0) return 0
    return (lastEntryIndex - maxIdx).coerceAtLeast(0)
}
internal fun entriesBelowViewport(visibleKeys: List<Any?>, entryIndexByKey: Map<String, Int>, lastEntryIndex: Int): Int = entriesBelowViewportIndexed(visibleKeys.size, { visibleKeys[it] }, entryIndexByKey, lastEntryIndex)
internal fun shouldShowJumpToLatest(entriesBelow: Int, newCount: Int): Boolean = entriesBelow >= 2 || (entriesBelow >= 1 && newCount > 0); internal fun jumpBadgeLabel(count: Int): String = if (count > 99) "99+" else count.toString(); internal fun shouldFollowHistorySync(hasUserScrolledAway: Boolean, hasTopScrollRequest: Boolean, isSearchJumping: Boolean): Boolean = !hasUserScrolledAway && !hasTopScrollRequest && !isSearchJumping; internal fun shouldFollowImeInsetChange(prevImeBottomPx: Int, nextImeBottomPx: Int, isPinnedToBottom: Boolean, isUserScrolling: Boolean, isJumpingToLatest: Boolean): Boolean = prevImeBottomPx != nextImeBottomPx && isPinnedToBottom && !isUserScrolling && !isJumpingToLatest; internal fun firstSyncedNewMessageId(baseline: Set<String>, messages: List<ChatMessage>): String? { if (baseline.isEmpty() || messages.isEmpty()) return null; val lastKnownIdx = messages.indexOfLast { it.id.isNotEmpty() && it.id in baseline }; if (lastKnownIdx < 0 || lastKnownIdx + 1 >= messages.size) return null; for (i in (lastKnownIdx + 1) until messages.size) { val m = messages[i]; if (m.id.isEmpty() || m.role == "context_rotation" || m.role == "internal") continue; return m.id }; return null }
