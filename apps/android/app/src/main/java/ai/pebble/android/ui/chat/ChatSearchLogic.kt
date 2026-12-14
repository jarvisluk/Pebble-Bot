package ai.pebble.android.ui.chat

import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.HistoryHit

internal const val CHAT_SEARCH_DEBOUNCE_MS = 250L

/** A history hit plus the timeline entry it maps to; `entryIndex == null` means not in the loaded window. */
internal data class ChatSearchHit(val hit: HistoryHit, val entryIndex: Int?) {
    val loaded: Boolean get() = entryIndex != null
}

internal data class ChatSearchPosition(val index: Int, val total: Int) {
    val label: String get() = "$index/$total"
}

/** Message id → timeline entry index. Messages folded into a collab chip map to that chip. */
internal fun timelineIndexByMessageId(entries: List<TimelineEntry>): Map<String, Int> {
    val out = HashMap<String, Int>(entries.size * 2)
    entries.forEachIndexed { i, entry ->
        when (entry) {
            is TimelineEntry.Message -> if (entry.msg.id.isNotEmpty()) out[entry.msg.id] = i
            is TimelineEntry.Collab -> entry.items.forEach { m -> if (m.id.isNotEmpty()) out[m.id] = i }
        }
    }
    return out
}

internal fun annotateHits(hits: List<HistoryHit>, indexById: Map<String, Int>): List<ChatSearchHit> =
    hits.map { ChatSearchHit(it, indexById[it.messageId]) }

/**
 * Steps through jumpable hits. Hits are newest-first, so "older" moves toward higher
 * indexes. Returns the next hit index, or -1 when nothing is jumpable.
 */
internal fun stepHit(hits: List<ChatSearchHit>, current: Int, older: Boolean): Int {
    val step = if (older) 1 else -1
    var i = if (current < 0) (if (older) -1 else hits.size) else current
    while (true) {
        i += step
        if (i < 0 || i >= hits.size) {
            return if (current >= 0 && hits.getOrNull(current)?.loaded == true) current else -1
        }
        if (hits[i].loaded) return i
    }
}

/** 1-based position of [current] among jumpable hits (1 = newest), plus their count. */
internal fun hitPosition(hits: List<ChatSearchHit>, current: Int): ChatSearchPosition {
    var total = 0
    var index = 0
    hits.forEachIndexed { i, h ->
        if (!h.loaded) return@forEachIndexed
        total += 1
        if (i == current) index = total
    }
    return ChatSearchPosition(index, total)
}

/** Case-insensitive substring match ranges of [query] inside [text]. */
internal fun highlightRanges(text: String, query: String): List<IntRange> {
    val q = query.trim()
    if (q.isEmpty() || text.isEmpty()) return emptyList()
    val out = mutableListOf<IntRange>()
    var pos = 0
    while (pos <= text.length - q.length) {
        val idx = text.indexOf(q, startIndex = pos, ignoreCase = true)
        if (idx < 0) break
        out.add(idx until idx + q.length)
        pos = idx + q.length
    }
    return out
}

/** Peer bot id for collaboration hits (bot_in / bot_out), otherwise null. */
internal fun searchHitPeerId(hit: HistoryHit): String? {
    val raw = when (hit.role) {
        "bot_in" -> hit.from
        "bot_out" -> hit.to
        else -> null
    } ?: return null
    return raw.removePrefix("bot:").takeIf { it.isNotEmpty() }
}

/** Visible messages that arrived after the user left the bottom (baseline = ids seen then). */
internal fun countNewSince(baseline: Set<String>?, messages: List<ChatMessage>): Int {
    if (baseline == null) return 0
    var n = 0
    for (m in messages) {
        if (m.id.isEmpty() || m.id in baseline) continue
        if (m.role == "context_rotation" || m.role == "internal") continue
        n += 1
    }
    return n
}

/** LazyColumn index for a timeline entry, accounting for a live-turn card inserted mid-list. */
internal fun lazyIndexForEntry(entryIndex: Int, liveInsertIdx: Int?, entryCount: Int): Int =
    if (liveInsertIdx != null && liveInsertIdx < entryCount && entryIndex >= liveInsertIdx) entryIndex + 1 else entryIndex

/** Keys rendered after the timeline entries (live card, approvals, questions, errors, padding). */
internal fun isChatTailKey(key: Any?): Boolean {
    val k = key as? String ?: return false
    return k == "bottom_pad" || k == "sync_indicator" || k == "send_err" || k == "busy_indicator" || k == "compacting_indicator" ||
        k.startsWith("departing_") || k.startsWith("apr_") || k.startsWith("q_")
}

/**
 * How many timeline entries sit below the viewport (0 = the latest entry is visible).
 * Any visible tail item counts as being at the bottom.
 */
internal fun entriesBelowViewport(
    visibleKeys: List<Any?>,
    entryIndexByKey: Map<String, Int>,
    lastEntryIndex: Int,
): Int {
    if (lastEntryIndex < 0 || visibleKeys.isEmpty()) return 0
    var maxIdx = -1
    for (key in visibleKeys) {
        if (isChatTailKey(key)) return 0
        val idx = (key as? String)?.let { entryIndexByKey[it] } ?: continue
        if (idx > maxIdx) maxIdx = idx
    }
    if (maxIdx < 0) return 0
    return (lastEntryIndex - maxIdx).coerceAtLeast(0)
}

/**
 * Shows "jump to latest" once at least two entries are out of view, or as soon as new
 * messages pile up below. A single pending entry is the auto-follow scroll in flight.
 */
internal fun shouldShowJumpToLatest(entriesBelow: Int, newCount: Int): Boolean =
    entriesBelow >= 2 || (entriesBelow >= 1 && newCount > 0)

internal fun jumpBadgeLabel(count: Int): String = if (count > 99) "99+" else count.toString()

internal fun shouldFollowHistorySync(
    hasUserScrolledAway: Boolean,
    hasTopScrollRequest: Boolean,
    isSearchJumping: Boolean,
): Boolean = !hasUserScrolledAway && !hasTopScrollRequest && !isSearchJumping
