package ai.pebble.android.data

import androidx.compose.runtime.Immutable
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.decodeFromJsonElement
import kotlinx.serialization.json.longOrNull
import java.time.Instant

internal const val MAX_LIVE_TEXT_CHARS = 65_536
internal const val MAX_LIVE_SEGMENTS = 40

@Immutable
internal sealed interface LiveTimelineItem {
    val id: String
    val order: Long
    val createdAt: Long

    @Immutable
    data class Segment(
        override val id: String,
        val seq: Long,
        val kind: String,
        val text: String,
        override val createdAt: Long,
        override val order: Long,
        val isActive: Boolean = false,
    ) : LiveTimelineItem

    @Immutable
    data class ToolBurst(
        override val id: String,
        val steps: List<LiveTurnStep>,
        val chips: List<String>,
        override val createdAt: Long,
        override val order: Long,
    ) : LiveTimelineItem
}

internal fun JsonObject.numField(key: String, fallback: Long = 0L): Long =
    (this[key] as? JsonPrimitive)?.longOrNull ?: fallback

internal fun JsonObject.optNonNegIntField(key: String): Int? =
    (this[key] as? JsonPrimitive)?.longOrNull?.takeIf { it >= 0L && it <= Int.MAX_VALUE }?.toInt()

internal fun JsonObject.positiveNumField(key: String, fallback: Long): Long =
    (this[key] as? JsonPrimitive)?.longOrNull?.takeIf { it > 0L } ?: fallback

internal fun mergeChunkWithUtf16Offset(
    existing: String,
    existingOffset: Int?,
    chunk: String,
    chunkOffset: Int?,
    limit: Int = MAX_LIVE_TEXT_CHARS,
): Pair<String, Int?> {
    if (chunk.isEmpty()) return existing to existingOffset
    if (chunkOffset == null || chunkOffset < 0) {
        val nextText = appendCappedTail(existing, chunk, limit)
        val nextOffset = existingOffset?.let { it + chunk.length }
        return nextText to nextOffset
    }
    val curEnd = maxOf(existingOffset ?: 0, existing.length)
    val chunkEnd = chunkOffset + chunk.length
    if (chunkEnd <= curEnd) {
        return existing to curEnd
    }
    val delta = if (chunkOffset < curEnd) {
        val overlap = curEnd - chunkOffset
        if (overlap >= chunk.length) return existing to curEnd
        chunk.substring(overlap)
    } else {
        chunk
    }
    return appendCappedTail(existing, delta, limit) to chunkEnd
}

internal fun JsonObject.strField(key: String): String =
    (this[key] as? JsonPrimitive)?.content.orEmpty()

internal fun JsonObject.liveTurnField(key: String): LiveTurn? {
    val obj = this[key] as? JsonObject ?: return null
    return runCatching { HubJson.decodeFromJsonElement<LiveTurn>(obj) }.getOrNull()
}

private fun JsonObject.segmentsField(key: String): List<LiveTurnSegment>? {
    val arr = this[key] as? JsonArray ?: return null
    return runCatching { HubJson.decodeFromJsonElement<List<LiveTurnSegment>>(arr) }
        .getOrNull()
        ?.filter { it.text.isNotBlank() }
        ?.takeLast(MAX_LIVE_SEGMENTS)
}

private fun JsonObject.planField(key: String): LiveTurnPlan? {
    val obj = this[key] as? JsonObject ?: return null
    val parsed = runCatching { HubJson.decodeFromJsonElement<LiveTurnPlan>(obj) }.getOrNull()
    return parsed?.takeIf { it.total > 0 }
}

private fun JsonObject.retryField(key: String): LiveTurnRetry? {
    val obj = this[key] as? JsonObject ?: return null
    val parsed = runCatching { HubJson.decodeFromJsonElement<LiveTurnRetry>(obj) }.getOrNull()
    return parsed?.takeIf { it.attempt > 0 }
}

private fun mergeLiveSegments(
    existing: List<LiveTurnSegment>?,
    incoming: List<LiveTurnSegment>?,
): List<LiveTurnSegment>? {
    if (incoming.isNullOrEmpty()) return existing
    var allNonBlank = true
    for (i in incoming.indices) {
        if (incoming[i].text.isBlank()) { allNonBlank = false; break }
    }
    val inc = if (allNonBlank) incoming else incoming.filter { it.text.isNotBlank() }
    if (inc.isEmpty()) return existing
    var incSorted = true
    for (i in 1 until inc.size) {
        if (inc[i].seq <= inc[i - 1].seq) { incSorted = false; break }
    }
    val cur = existing
    if (cur.isNullOrEmpty()) {
        val ordered = if (incSorted) inc else inc.sortedBy { it.seq }
        return if (ordered.size <= MAX_LIVE_SEGMENTS) ordered else ordered.takeLast(MAX_LIVE_SEGMENTS)
    }
    if (incSorted && inc[0].seq > cur[cur.size - 1].seq) {
        val total = cur.size + inc.size
        val out = ArrayList<LiveTurnSegment>(minOf(total, MAX_LIVE_SEGMENTS))
        val skip = (total - MAX_LIVE_SEGMENTS).coerceAtLeast(0)
        for (i in skip until cur.size) out.add(cur[i])
        val incStart = (skip - cur.size).coerceAtLeast(0)
        for (i in incStart until inc.size) out.add(inc[i])
        return out
    }
    val bySeq = LinkedHashMap<Long, LiveTurnSegment>(cur.size + inc.size)
    for (seg in cur) bySeq[seg.seq] = seg
    for (seg in inc) {
        val prev = bySeq[seg.seq]
        bySeq[seg.seq] = if (prev != null) {
            seg.copy(
                order = if (seg.order > 0L) seg.order else prev.order,
                createdAt = if (seg.createdAt > 0L) seg.createdAt else prev.createdAt,
            )
        } else {
            seg
        }
    }
    return bySeq.values.sortedBy { it.seq }.takeLast(MAX_LIVE_SEGMENTS)
}

private fun mergeInterimFields(
    existing: LiveTurn,
    inSegSeq: Long,
    inKind: String?,
    inText: String?,
    inSegments: List<LiveTurnSegment>?,
    inPlan: LiveTurnPlan?,
    inInterimOrder: Long = 0L,
    inInterimOffset: Int? = null,
    deltaChunk: String = "",
    turnIdOverride: String? = null,
    sessionIdOverride: String? = null,
    turnOverride: Int? = null,
    startedAtOverride: Long? = null,
    afterMessageIdOverride: String? = null,
    stepsOverride: List<LiveTurnStep>? = null,
    toolsOverride: List<String>? = null,
    toolCountOverride: Int? = null,
    lastToolOverride: String? = null,
    textOverride: String? = null,
    textOffsetOverride: Int? = existing.textOffset,
): LiveTurn {
    val normKind = inKind?.trim().orEmpty()
    val normText = inText.orEmpty()
    var nextSeq = existing.segmentSeq
    var nextKind = existing.interimKind
    var nextText = existing.interimText
    var nextOrder = existing.interimOrder
    var nextInterimOffset = existing.interimOffset
    if (inSegSeq > existing.segmentSeq) {
        nextSeq = inSegSeq
        if (normKind.isNotEmpty()) nextKind = normKind
        when {
            normText.isNotEmpty() -> {
                nextText = normText
                nextInterimOffset = inInterimOffset?.takeIf { it >= 0 }?.let { maxOf(it, normText.length) }
            }
            nextKind == "prose" && deltaChunk.isNotEmpty() -> {
                val trimmed = deltaChunk.trimStart().takeLast(MAX_LIVE_TEXT_CHARS)
                nextText = trimmed
                nextInterimOffset = inInterimOffset?.takeIf { it >= 0 }?.let { maxOf(it + trimmed.length, trimmed.length) }
            }
            else -> {
                nextText = ""
                nextInterimOffset = inInterimOffset?.takeIf { it >= 0 }
            }
        }
        nextOrder = if (inInterimOrder > 0L) inInterimOrder else 0L
    } else if (inSegSeq == existing.segmentSeq && inSegSeq > 0L) {
        if (normKind.isNotEmpty() && nextKind.isNullOrEmpty()) nextKind = normKind
        val curText = existing.interimText.orEmpty()
        val curEnd = maxOf(existing.interimOffset ?: 0, curText.length)
        val inEnd = maxOf(inInterimOffset ?: 0, normText.length)
        val isOlderOffsetSnapshot = deltaChunk.isEmpty() &&
            inInterimOffset != null &&
            existing.interimOffset != null &&
            inEnd < curEnd
        if (normKind == "thought" && normText.isNotEmpty() && normText != curText) {
            nextText = normText
            nextInterimOffset = if (inInterimOffset != null && inInterimOffset >= 0) maxOf(inInterimOffset, normText.length) else existing.interimOffset
        } else if (!isOlderOffsetSnapshot && normText.isNotEmpty() && (inEnd > curEnd || normText.length >= curText.length || normText.length >= MAX_LIVE_TEXT_CHARS) && normText != curText) {
            nextText = normText
            nextInterimOffset = if (inInterimOffset != null && inInterimOffset >= 0) {
                maxOf(curEnd, inInterimOffset, normText.length)
            } else {
                existing.interimOffset?.let { maxOf(it, normText.length) }
            }
        } else if (nextKind == "prose" && normText.isEmpty() && deltaChunk.isNotEmpty()) {
            val (mergedInterim, mergedOff) = mergeChunkWithUtf16Offset(
                existing = curText,
                existingOffset = existing.interimOffset,
                chunk = deltaChunk,
                chunkOffset = inInterimOffset,
                limit = MAX_LIVE_TEXT_CHARS,
            )
            nextText = mergedInterim
            nextInterimOffset = mergedOff
        }
        if (inInterimOrder > 0L) {
            nextOrder = maxOf(nextOrder, inInterimOrder)
        }
    } else if (existing.segmentSeq == 0L && (normText.isNotEmpty() || deltaChunk.isNotEmpty())) {
        nextSeq = if (inSegSeq > 0L) inSegSeq else 1L
        nextKind = normKind.ifEmpty { "prose" }
        if (normText.isNotEmpty()) {
            nextText = normText
            nextInterimOffset = inInterimOffset?.takeIf { it >= 0 }?.let { maxOf(it, normText.length) }
        } else {
            val trimmed = deltaChunk.trimStart().takeLast(MAX_LIVE_TEXT_CHARS)
            nextText = trimmed
            nextInterimOffset = inInterimOffset?.takeIf { it >= 0 }?.let { maxOf(it + trimmed.length, trimmed.length) }
        }
        if (inInterimOrder > 0L) {
            nextOrder = inInterimOrder
        }
    } else if (inInterimOrder > 0L && nextOrder <= 0L) {
        nextOrder = inInterimOrder
    }
    val mergedSegments = mergeLiveSegments(existing.segments, inSegments)
    val mergedPlan = inPlan?.takeIf { it.total > 0 } ?: existing.plan
    return existing.copy(
        turnId = turnIdOverride ?: existing.turnId,
        sessionId = if (sessionIdOverride != null || turnIdOverride != null) sessionIdOverride else existing.sessionId,
        turn = turnOverride ?: existing.turn,
        startedAt = startedAtOverride ?: existing.startedAt,
        afterMessageId = afterMessageIdOverride ?: existing.afterMessageId,
        steps = stepsOverride ?: existing.steps,
        tools = toolsOverride ?: existing.tools,
        toolCount = toolCountOverride ?: existing.toolCount,
        lastTool = lastToolOverride ?: existing.lastTool,
        text = textOverride ?: existing.text,
        segmentSeq = nextSeq,
        interimKind = nextKind,
        interimText = nextText,
        interimOrder = nextOrder,
        segments = mergedSegments,
        plan = mergedPlan,
        textOffset = textOffsetOverride,
        interimOffset = nextInterimOffset,
    )
}

internal fun liveTurnStepsFromStatus(live: LiveTurn): List<LiveTurnStep> {
    val steps = live.steps
    if (!steps.isNullOrEmpty()) {
        var alreadyNormalized = true
        for (i in steps.indices) {
            val s = steps[i]
            if ((s.kind != "tool" && s.kind.isNotEmpty()) || s.seq <= 0L) {
                alreadyNormalized = false
                break
            }
        }
        if (alreadyNormalized) return steps
        val out = ArrayList<LiveTurnStep>(steps.size)
        var seqIdx = 0
        for (i in steps.indices) {
            val s = steps[i]
            if (s.kind == "tool" || s.kind.isEmpty()) {
                seqIdx += 1
                out.add(if (s.seq > 0L) s else s.copy(seq = seqIdx.toLong()))
            }
        }
        return out
    }
    val tools = live.tools ?: return emptyList()
    return tools.mapIndexed { i, tool ->
        LiveTurnStep(seq = (i + 1).toLong(), kind = "tool", tool = tool, createdAt = live.startedAt)
    }
}

internal fun normalizeLiveSegmentsFromStatus(raw: List<LiveTurnSegment>?): List<LiveTurnSegment>? {
    if (raw == null) return null
    val size = raw.size
    if (size == 0) return raw
    var allNonBlank = true
    var sorted = true
    var prevSeq = Long.MIN_VALUE
    for (i in 0 until size) {
        val seg = raw[i]
        if (seg.text.isBlank()) {
            allNonBlank = false
            break
        }
        if (seg.seq < prevSeq) sorted = false
        prevSeq = seg.seq
    }
    if (allNonBlank && sorted && size <= MAX_LIVE_SEGMENTS) return raw
    val filtered = if (allNonBlank) ArrayList(raw) else ArrayList<LiveTurnSegment>(size).apply {
        for (i in 0 until size) {
            val seg = raw[i]
            if (seg.text.isNotBlank()) add(seg)
        }
    }
    if (filtered.size <= 1) return filtered
    if (!sorted || !allNonBlank) {
        var isSorted = true
        for (i in 1 until filtered.size) {
            if (filtered[i].seq < filtered[i - 1].seq) { isSorted = false; break }
        }
        if (!isSorted) filtered.sortBy { it.seq }
    }
    return if (filtered.size <= MAX_LIVE_SEGMENTS) filtered else filtered.subList(filtered.size - MAX_LIVE_SEGMENTS, filtered.size).toList()
}

internal fun liveTurnStateFromStatus(live: LiveTurn): LiveTurn {
    val steps = liveTurnStepsFromStatus(live)
    val text = live.text.orEmpty().takeLast(MAX_LIVE_TEXT_CHARS)
    val interimText = live.interimText?.takeIf { it.isNotBlank() } ?: text.trim().ifEmpty { null }
    val interimKind = live.interimKind?.takeIf { it.isNotBlank() } ?: if (interimText != null) "prose" else null
    val segSeq = if (live.segmentSeq > 0L) live.segmentSeq else if (interimText != null) 1L else 0L
    return live.copy(
        steps = steps,
        toolCount = maxOf(live.toolCount, steps.size),
        lastTool = live.lastTool?.takeIf { it.isNotEmpty() } ?: steps.lastOrNull()?.tool?.takeIf { it.isNotEmpty() },
        text = text,
        segmentSeq = segSeq,
        interimKind = interimKind,
        interimText = interimText,
        interimOrder = live.interimOrder,
        segments = normalizeLiveSegmentsFromStatus(live.segments),
        plan = live.plan?.takeIf { it.total > 0 },
        textOffset = live.textOffset?.takeIf { it >= 0 },
        interimOffset = live.interimOffset?.takeIf { it >= 0 },
    )
}

internal fun parseTurnSteerEpoch(turnId: String?): Int {
    if (turnId.isNullOrEmpty()) return 0
    val idx = turnId.lastIndexOf(":s")
    if (idx < 0 || idx + 2 >= turnId.length) return 0
    var n = 0
    for (i in (idx + 2) until turnId.length) {
        val ch = turnId[i]
        if (ch < '0' || ch > '9') return 0
        n = n * 10 + (ch - '0')
    }
    return n
}

private fun turnIdSessionTurnPrefix(turnId: String): String {
    val first = turnId.indexOf(':')
    if (first <= 0) return ""
    val second = turnId.indexOf(':', first + 1)
    if (second <= first + 1) return ""
    return turnId.substring(0, second + 1)
}

internal fun isStaleLiveTurnEvent(
    existing: LiveTurn?,
    incomingTurnId: String,
    incomingSessionId: String?,
    incomingTurn: Int?,
): Boolean {
    if (existing == null) return false
    val curTurnId = existing.turnId.trim()
    val inTurnId = incomingTurnId.trim()
    if (curTurnId.isNotEmpty() && inTurnId.isNotEmpty() && curTurnId == inTurnId) {
        return false
    }
    val curSession = existing.sessionId?.trim().orEmpty()
    val inSession = incomingSessionId?.trim().orEmpty()
    val sameSession = curSession.isEmpty() || inSession.isEmpty() || curSession == inSession
    if (!sameSession) return false
    val curTurn = existing.turn ?: 0
    val inTurn = incomingTurn ?: 0
    if (curTurn > 0 && inTurn > 0) {
        if (inTurn < curTurn) return true
        if (inTurn == curTurn && curTurnId.isNotEmpty() && inTurnId.isNotEmpty()) {
            return parseTurnSteerEpoch(inTurnId) < parseTurnSteerEpoch(curTurnId)
        }
        return false
    }
    if (curTurnId.isNotEmpty() && inTurnId.isNotEmpty()) {
        val curPrefix = turnIdSessionTurnPrefix(curTurnId)
        val inPrefix = turnIdSessionTurnPrefix(inTurnId)
        if (curPrefix.isNotEmpty() && curPrefix == inPrefix) {
            return parseTurnSteerEpoch(inTurnId) < parseTurnSteerEpoch(curTurnId)
        }
    }
    return false
}

internal fun isSameLiveTurnIdentity(
    existing: LiveTurn?,
    incomingTurnId: String,
    incomingSessionId: String?,
    incomingTurn: Int?,
    incomingAfterMessageId: String?,
    currentInHandoff: Boolean = false,
): Boolean {
    if (existing == null) return false
    val curTurnId = existing.turnId.trim()
    val inTurnId = incomingTurnId.trim()
    if (currentInHandoff && (curTurnId.isEmpty() || inTurnId.isEmpty())) {
        return false
    }
    if (curTurnId.isNotEmpty() && inTurnId.isNotEmpty() && curTurnId != inTurnId) {
        return false
    }
    val curSid = existing.sessionId?.trim().orEmpty()
    val inSid = incomingSessionId?.trim().orEmpty()
    if (curSid.isNotEmpty() && inSid.isNotEmpty() && curSid != inSid) {
        return false
    }
    val curTurn = existing.turn ?: 0
    val inTurn = incomingTurn ?: 0
    if (curTurn > 0 && inTurn > 0 && curTurn != inTurn) {
        return false
    }
    val curAfter = existing.afterMessageId?.trim().orEmpty()
    val inAfter = incomingAfterMessageId?.trim().orEmpty()
    if (curAfter.isNotEmpty() && inAfter.isNotEmpty() && curAfter != inAfter) {
        return false
    }
    return true
}

internal fun mergeLiveTurnStatus(existing: LiveTurn?, incoming: LiveTurn?): LiveTurn? {
    if (incoming == null || incoming.turnId.isEmpty()) return null
    if (isStaleLiveTurnEvent(existing, incoming.turnId, incoming.sessionId, incoming.turn)) {
        return existing
    }
    val normalized = liveTurnStateFromStatus(incoming)
    if (existing == null || !isSameLiveTurnIdentity(existing, normalized.turnId, normalized.sessionId, normalized.turn, normalized.afterMessageId)) {
        return normalized
    }
    val existingSteps = existing.steps.orEmpty()
    val incomingSteps = normalized.steps.orEmpty()
    val mergedSteps = mergeLiveSteps(existingSteps, incomingSteps)
    val existingText = existing.text.orEmpty()
    val incomingText = normalized.text.orEmpty()
    val existingTextEnd = maxOf(existing.textOffset ?: 0, existingText.length)
    val incomingTextEnd = maxOf(normalized.textOffset ?: 0, incomingText.length)
    val takeIncomingText = if (existing.textOffset != null && normalized.textOffset != null) {
        incomingTextEnd > existingTextEnd ||
            (incomingTextEnd == existingTextEnd && incomingText.length > existingText.length)
    } else {
        incomingTextEnd > existingTextEnd ||
            incomingText.length > existingText.length ||
            (incomingText.length >= MAX_LIVE_TEXT_CHARS && incomingText != existingText)
    }
    val mergedText = if (takeIncomingText) incomingText else existingText
    val mergedTextOffset = if (existing.textOffset != null || normalized.textOffset != null) {
        maxOf(existingTextEnd, incomingTextEnd)
    } else {
        null
    }
    val mergedToolCount = maxOf(existing.toolCount, normalized.toolCount, mergedSteps.size)
    val incomingIsNewer = incomingSteps.size > existingSteps.size || normalized.toolCount > existing.toolCount
    val mergedLastTool = if (incomingIsNewer) {
        normalized.lastTool?.takeIf { it.isNotEmpty() }
            ?: mergedSteps.lastOrNull()?.tool?.takeIf { it.isNotEmpty() }
            ?: existing.lastTool
    } else {
        existing.lastTool?.takeIf { it.isNotEmpty() }
            ?: normalized.lastTool?.takeIf { it.isNotEmpty() }
            ?: mergedSteps.lastOrNull()?.tool?.takeIf { it.isNotEmpty() }
    }
    return mergeInterimFields(
        existing = existing,
        inSegSeq = normalized.segmentSeq,
        inKind = normalized.interimKind,
        inText = normalized.interimText,
        inSegments = normalized.segments,
        inPlan = normalized.plan,
        inInterimOrder = normalized.interimOrder,
        inInterimOffset = normalized.interimOffset,
        turnIdOverride = existing.turnId,
        sessionIdOverride = normalized.sessionId ?: existing.sessionId,
        turnOverride = normalized.turn ?: existing.turn,
        startedAtOverride = if (normalized.startedAt > 0L) normalized.startedAt else existing.startedAt,
        afterMessageIdOverride = normalized.afterMessageId?.takeIf { it.isNotEmpty() } ?: existing.afterMessageId,
        stepsOverride = mergedSteps,
        toolsOverride = normalized.tools ?: existing.tools,
        toolCountOverride = mergedToolCount,
        lastToolOverride = mergedLastTool,
        textOverride = mergedText,
        textOffsetOverride = mergedTextOffset,
    )
}

internal fun mergeLiveSteps(
    existing: List<LiveTurnStep>,
    incoming: List<LiveTurnStep>,
): List<LiveTurnStep> {
    if (incoming.isEmpty()) return existing
    if (existing.isEmpty()) return incoming
    var existingSortedSeq = existing[0].seq > 0L
    if (existingSortedSeq) {
        for (i in 1 until existing.size) {
            val s = existing[i].seq
            if (s <= existing[i - 1].seq) { existingSortedSeq = false; break }
        }
    }
    if (existingSortedSeq) {
        var prevSeq = existing[existing.size - 1].seq
        var monotonicAppend = true
        for (i in incoming.indices) {
            val s = incoming[i].seq
            if (s <= prevSeq) { monotonicAppend = false; break }
            prevSeq = s
        }
        if (monotonicAppend) {
            val out = ArrayList<LiveTurnStep>(existing.size + incoming.size)
            out.addAll(existing)
            out.addAll(incoming)
            return out
        }
    }
    val bySeq = LinkedHashMap<Long, LiveTurnStep>(existing.size + incoming.size)
    var unsequenced: ArrayList<LiveTurnStep>? = null
    for (s in existing) {
        if (s.seq > 0L) bySeq[s.seq] = s else (unsequenced ?: ArrayList<LiveTurnStep>().also { unsequenced = it }).add(s)
    }
    for (s in incoming) {
        if (s.seq > 0L) {
            val prev = bySeq[s.seq]
            if (prev == null) {
                bySeq[s.seq] = s
            } else if (prev.order <= 0L && s.order > 0L) {
                bySeq[s.seq] = prev.copy(order = s.order)
            }
        } else {
            (unsequenced ?: ArrayList<LiveTurnStep>().also { unsequenced = it }).add(s)
        }
    }
    val sequenced = bySeq.values.sortedBy { it.seq }
    val unseq = unsequenced
    return if (unseq == null) sequenced else sequenced + unseq
}

internal fun reduceToolUseEvent(
    existing: LiveTurn?,
    p: JsonObject,
    nowMs: Long = System.currentTimeMillis(),
): LiveTurn {
    val tool = p.strField("tool")
    val turnId = p.strField("turnId")
    val inSessionId = p.strField("sessionId").ifEmpty { null }
    val inTurn = (p["turn"] as? JsonPrimitive)?.longOrNull?.toInt()
    val inAfterMessageId = p.strField("afterMessageId").ifEmpty { null }
    if (existing != null && isStaleLiveTurnEvent(existing, turnId, inSessionId, inTurn)) {
        return existing
    }
    val sameTurn = existing != null && isSameLiveTurnIdentity(existing, turnId, inSessionId, inTurn, inAfterMessageId)
    val rawSeq = p.numField("seq", 0L)
    val order = p.numField("order", 0L)
    val prevSteps = if (sameTurn) existing.steps.orEmpty() else emptyList()
    val seq = if (rawSeq > 0L) rawSeq else (prevSteps.maxOfOrNull { it.seq } ?: 0L) + 1L
    val createdAt = p.positiveNumField("createdAt", nowMs)
    val startedFallback = if (sameTurn && existing.startedAt > 0L) existing.startedAt else createdAt
    val startedAt = p.positiveNumField("startedAt", startedFallback)
    val step = LiveTurnStep(seq = seq, kind = "tool", tool = tool, createdAt = createdAt, order = order)
    val inSegSeq = p.numField("segmentSeq", 0L)
    val inKind = p.strField("interimKind").ifEmpty { null }
    val inText = p.strField("interimText").ifEmpty { null }
    val inInterimOrder = p.numField("interimOrder", 0L)
    val inInterimOffset = p.optNonNegIntField("interimOffset")
    val inSegments = p.segmentsField("segments")
    val inPlan = p.planField("plan")
    if (sameTurn) {
        val nextSteps: List<LiveTurnStep> = when {
            tool.isEmpty() -> prevSteps
            prevSteps.isEmpty() -> listOf(step)
            step.seq > prevSteps[prevSteps.lastIndex].seq -> ArrayList<LiveTurnStep>(prevSteps.size + 1).apply {
                addAll(prevSteps)
                add(step)
            }
            else -> {
                var dupeIdx = -1
                if (rawSeq > 0L) {
                    for (i in prevSteps.lastIndex downTo 0) {
                        val s = prevSteps[i].seq
                        if (s == rawSeq) { dupeIdx = i; break }
                        if (s < rawSeq) break
                    }
                }
                if (dupeIdx >= 0) {
                    val prev = prevSteps[dupeIdx]
                    if (order > 0L && prev.order <= 0L) {
                        ArrayList(prevSteps).apply { this[dupeIdx] = prev.copy(order = order) }
                    } else {
                        prevSteps
                    }
                } else {
                    var insertAt = prevSteps.size
                    while (insertAt > 0 && prevSteps[insertAt - 1].seq > step.seq) {
                        insertAt -= 1
                    }
                    ArrayList<LiveTurnStep>(prevSteps.size + 1).apply {
                        addAll(prevSteps)
                        add(insertAt, step)
                    }
                }
            }
        }
        val payloadCount = p.numField("toolCount", 0L).toInt().coerceAtLeast(0)
        return mergeInterimFields(
            existing = existing,
            inSegSeq = inSegSeq,
            inKind = inKind,
            inText = inText,
            inSegments = inSegments,
            inPlan = inPlan,
            inInterimOrder = inInterimOrder,
            inInterimOffset = inInterimOffset,
            turnIdOverride = turnId.ifEmpty { existing.turnId },
            sessionIdOverride = p.strField("sessionId").ifEmpty { existing.sessionId.orEmpty() }.ifEmpty { null },
            turnOverride = (p["turn"] as? JsonPrimitive)?.longOrNull?.toInt() ?: existing.turn,
            startedAtOverride = if (existing.startedAt > 0L) existing.startedAt else startedAt,
            afterMessageIdOverride = inAfterMessageId ?: existing.afterMessageId,
            stepsOverride = nextSteps,
            toolCountOverride = maxOf(existing.toolCount, payloadCount, nextSteps.size),
            lastToolOverride = tool.ifEmpty { existing.lastTool.orEmpty() }.ifEmpty { null },
        )
    }
    val initialSteps = if (tool.isEmpty()) emptyList() else listOf(step)
    val payloadCount = p.numField("toolCount", initialSteps.size.toLong()).toInt().coerceAtLeast(0)
    return LiveTurn(
        turnId = turnId,
        sessionId = p.strField("sessionId").ifEmpty { null },
        turn = (p["turn"] as? JsonPrimitive)?.longOrNull?.toInt(),
        startedAt = startedAt,
        afterMessageId = inAfterMessageId,
        steps = initialSteps,
        toolCount = maxOf(payloadCount, initialSteps.size),
        lastTool = tool.ifEmpty { null },
        text = "",
        segmentSeq = if (inSegSeq > 0L) inSegSeq else if (inText != null) 1L else 0L,
        interimKind = inKind ?: if (inText != null) "prose" else null,
        interimText = inText,
        interimOrder = inInterimOrder,
        segments = inSegments,
        plan = inPlan,
    )
}

internal fun reduceTurnChunkEvent(
    existing: LiveTurn?,
    p: JsonObject,
    nowMs: Long = System.currentTimeMillis(),
): LiveTurn? {
    val turnId = p.strField("turnId")
    val chunk = p.strField("chunk")
    val inSegSeq = p.numField("segmentSeq", 0L)
    val inKind = p.strField("interimKind").ifEmpty { null }
    val inText = p.strField("interimText").ifEmpty { null }
    val inInterimOrder = p.numField("interimOrder", 0L)
    val inTextOffset = p.optNonNegIntField("textOffset")
    val inInterimOffset = p.optNonNegIntField("interimOffset")
    val inSegments = p.segmentsField("segments")
    val hasInterim = inText != null || inSegSeq > 0L
    if (turnId.isEmpty() || (chunk.isEmpty() && !hasInterim)) return existing
    val inSessionId = p.strField("sessionId").ifEmpty { null }
    val inTurn = (p["turn"] as? JsonPrimitive)?.longOrNull?.toInt()
    val startedAt = p.positiveNumField("startedAt", nowMs)
    val inAfterMessageId = p.strField("afterMessageId").ifEmpty { null }
    if (isStaleLiveTurnEvent(existing, turnId, inSessionId, inTurn)) {
        return existing
    }
    return if (existing != null && isSameLiveTurnIdentity(existing, turnId, inSessionId, inTurn, inAfterMessageId)) {
        val (merged, mergedTextOffset) = if (chunk.isNotEmpty()) {
            mergeChunkWithUtf16Offset(
                existing = existing.text.orEmpty(),
                existingOffset = existing.textOffset,
                chunk = chunk,
                chunkOffset = inTextOffset,
                limit = MAX_LIVE_TEXT_CHARS,
            )
        } else {
            existing.text.orEmpty() to existing.textOffset
        }
        val effText = if (!hasInterim && chunk.isNotEmpty()) merged.trim().ifEmpty { null } else inText
        val effKind = if (!hasInterim && chunk.isNotEmpty()) "prose" else inKind
        mergeInterimFields(
            existing = existing,
            inSegSeq = inSegSeq,
            inKind = effKind,
            inText = effText,
            inSegments = inSegments,
            inPlan = null,
            inInterimOrder = inInterimOrder,
            inInterimOffset = inInterimOffset,
            deltaChunk = chunk,
            turnIdOverride = turnId,
            sessionIdOverride = inSessionId ?: existing.sessionId,
            turnOverride = inTurn ?: existing.turn,
            startedAtOverride = if (existing.startedAt > 0L) existing.startedAt else startedAt,
            afterMessageIdOverride = inAfterMessageId ?: existing.afterMessageId,
            textOverride = merged,
            textOffsetOverride = mergedTextOffset,
        )
    } else {
        val trimmedChunk = chunk.takeLast(MAX_LIVE_TEXT_CHARS)
        val initialTextOffset = inTextOffset?.let { it + chunk.length }
        val effText = inText ?: trimmedChunk.trim().ifEmpty { null }
        val effKind = inKind ?: if (effText != null) "prose" else null
        val initialInterimOffset = when {
            inInterimOffset == null -> null
            inText != null -> maxOf(inInterimOffset, inText.length)
            effText != null -> maxOf(inInterimOffset + effText.length, effText.length)
            else -> inInterimOffset
        }
        LiveTurn(
            turnId = turnId,
            sessionId = inSessionId,
            turn = inTurn,
            startedAt = startedAt,
            afterMessageId = inAfterMessageId,
            text = trimmedChunk,
            segmentSeq = if (inSegSeq > 0L) inSegSeq else if (effText != null) 1L else 0L,
            interimKind = effKind,
            interimText = effText,
            interimOrder = inInterimOrder,
            segments = inSegments,
            textOffset = initialTextOffset,
            interimOffset = initialInterimOffset,
        )
    }
}

internal fun reduceTurnPlanEvent(
    existing: LiveTurn?,
    p: JsonObject,
    nowMs: Long = System.currentTimeMillis(),
): LiveTurn? {
    val turnId = p.strField("turnId")
    val plan = p.planField("plan") ?: return existing
    if (turnId.isEmpty()) return existing
    val inSessionId = p.strField("sessionId").ifEmpty { null }
    val inTurn = (p["turn"] as? JsonPrimitive)?.longOrNull?.toInt()
    if (isStaleLiveTurnEvent(existing, turnId, inSessionId, inTurn)) {
        return existing
    }
    val startedAt = p.positiveNumField("startedAt", nowMs)
    val inAfterMessageId = p.strField("afterMessageId").ifEmpty { null }
    return if (existing != null && isSameLiveTurnIdentity(existing, turnId, inSessionId, inTurn, inAfterMessageId)) {
        existing.copy(
            turnId = turnId,
            sessionId = inSessionId ?: existing.sessionId,
            turn = inTurn ?: existing.turn,
            startedAt = if (existing.startedAt > 0L) existing.startedAt else startedAt,
            afterMessageId = inAfterMessageId ?: existing.afterMessageId,
            plan = plan,
        )
    } else {
        LiveTurn(
            turnId = turnId,
            sessionId = inSessionId,
            turn = inTurn,
            startedAt = startedAt,
            afterMessageId = inAfterMessageId,
            plan = plan,
        )
    }
}

internal fun reduceTurnRetryEvent(
    existing: LiveTurn?,
    p: JsonObject,
    nowMs: Long = System.currentTimeMillis(),
): LiveTurn? {
    val turnId = p.strField("turnId")
    if (turnId.isEmpty()) return existing
    val inSessionId = p.strField("sessionId").ifEmpty { null }
    val inTurn = (p["turn"] as? JsonPrimitive)?.longOrNull?.toInt()
    if (isStaleLiveTurnEvent(existing, turnId, inSessionId, inTurn)) {
        return existing
    }
    val retry = p.retryField("retry")
    val startedAt = p.positiveNumField("startedAt", nowMs)
    val inAfterMessageId = p.strField("afterMessageId").ifEmpty { null }
    return if (existing != null && isSameLiveTurnIdentity(existing, turnId, inSessionId, inTurn, inAfterMessageId)) {
        existing.copy(
            turnId = turnId,
            sessionId = inSessionId ?: existing.sessionId,
            turn = inTurn ?: existing.turn,
            startedAt = if (existing.startedAt > 0L) existing.startedAt else startedAt,
            afterMessageId = inAfterMessageId ?: existing.afterMessageId,
            retry = retry,
        )
    } else if (retry != null) {
        LiveTurn(
            turnId = turnId,
            sessionId = inSessionId,
            turn = inTurn,
            startedAt = startedAt,
            afterMessageId = inAfterMessageId,
            retry = retry,
        )
    } else {
        existing
    }
}

private data class RawTimelineEntry(
    val sortOrder: Long,
    val sortCreatedAt: Long,
    val typeRank: Int, // 0 = archived segment, 1 = tool step, 2 = active segment
    val seq: Long,
    val segment: LiveTimelineItem.Segment? = null,
    val step: LiveTurnStep? = null,
)

internal fun appendCappedTail(existing: String, chunk: String, limit: Int = MAX_LIVE_TEXT_CHARS): String {
    if (chunk.isEmpty()) return if (existing.length <= limit) existing else existing.substring(existing.length - limit)
    if (chunk.length >= limit) return if (chunk.length == limit) chunk else chunk.substring(chunk.length - limit)
    val total = existing.length + chunk.length
    if (total <= limit) return existing + chunk
    val keepFromExisting = limit - chunk.length
    val sb = StringBuilder(limit)
    sb.append(existing, existing.length - keepFromExisting, existing.length)
    sb.append(chunk)
    return sb.toString()
}

private val RAW_TIMELINE_ORDER_CMP = Comparator<RawTimelineEntry> { a, b ->
    var c = a.sortOrder.compareTo(b.sortOrder)
    if (c != 0) return@Comparator c
    c = a.sortCreatedAt.compareTo(b.sortCreatedAt)
    if (c != 0) return@Comparator c
    c = a.typeRank.compareTo(b.typeRank)
    if (c != 0) return@Comparator c
    a.seq.compareTo(b.seq)
}

private val RAW_TIMELINE_TIME_CMP = Comparator<RawTimelineEntry> { a, b ->
    var c = a.sortCreatedAt.compareTo(b.sortCreatedAt)
    if (c != 0) return@Comparator c
    c = a.typeRank.compareTo(b.typeRank)
    if (c != 0) return@Comparator c
    a.seq.compareTo(b.seq)
}

private const val NO_REPLY_WRAPPER_CHARS = " \t\r\n`*_\"'.。!" // i18n:allow-cjk

internal fun isNoReplyMarker(text: String): Boolean {
    var s = 0
    var e = text.length
    while (s < e && text[s] in NO_REPLY_WRAPPER_CHARS) s += 1
    while (e > s && text[e - 1] in NO_REPLY_WRAPPER_CHARS) e -= 1
    return e - s == 8 && text.regionMatches(s, "NO_REPLY", 0, 8, ignoreCase = true)
}

internal fun buildLiveTurnTimeline(liveTurn: LiveTurn): List<LiveTimelineItem> {
    val rawSegments = liveTurn.segments
    val rawSteps = liveTurnStepsFromStatus(liveTurn)
    var nonBlankSegCount = 0
    var maxSegSeq = 0L
    var lastNonBlankSeg: LiveTurnSegment? = null
    if (rawSegments != null) {
        for (i in 0 until rawSegments.size) {
            val seg = rawSegments[i]
            val segKind = seg.kind.trim().ifEmpty { "prose" }
            if (seg.text.isNotBlank() && !(segKind == "prose" && isNoReplyMarker(seg.text))) {
                nonBlankSegCount += 1
                if (seg.seq > maxSegSeq) maxSegSeq = seg.seq
                lastNonBlankSeg = seg
            }
        }
    }
    val rawActiveText = liveTurn.interimText?.trim().orEmpty().ifEmpty {
        if (nonBlankSegCount == 0) liveTurn.text?.trim().orEmpty() else ""
    }
    val activeKind = liveTurn.interimKind?.trim().orEmpty().ifEmpty { "prose" }
    val activeText = if (activeKind == "prose" && isNoReplyMarker(rawActiveText)) "" else rawActiveText
    val activeSeq = if (liveTurn.segmentSeq > 0L) {
        liveTurn.segmentSeq
    } else {
        maxSegSeq + 1L
    }
    val skipLastSegByMatch = activeText.isNotEmpty() && liveTurn.segmentSeq == 0L && lastNonBlankSeg != null &&
        lastNonBlankSeg.kind == activeKind && lastNonBlankSeg.text.trim() == activeText
    val skipSeq = if (activeText.isNotEmpty() && liveTurn.segmentSeq > 0L) liveTurn.segmentSeq else -1L

    var useOrder = liveTurn.interimOrder > 0L
    if (!useOrder && rawSegments != null && nonBlankSegCount > 0) {
        for (i in 0 until rawSegments.size) {
            val seg = rawSegments[i]
            if (seg.text.isBlank()) continue
            if (skipSeq > 0L && seg.seq == skipSeq) continue
            if (skipLastSegByMatch && seg === lastNonBlankSeg) continue
            if (seg.order > 0L) { useOrder = true; break }
        }
    }
    if (!useOrder) {
        for (i in 0 until rawSteps.size) {
            val step = rawSteps[i]
            if (step.tool.isNotBlank() && step.order > 0L) { useOrder = true; break }
        }
    }

    val entries = ArrayList<RawTimelineEntry>(nonBlankSegCount + rawSteps.size + 1)

    if (rawSegments != null && nonBlankSegCount > 0) {
        for (i in 0 until rawSegments.size) {
            val seg = rawSegments[i]
            if (seg.text.isBlank()) continue
            val normKind = seg.kind.trim().ifEmpty { "prose" }
            if (normKind == "prose" && isNoReplyMarker(seg.text)) continue
            if (skipSeq > 0L && seg.seq == skipSeq) continue
            if (skipLastSegByMatch && seg === lastNonBlankSeg) continue
            val item = LiveTimelineItem.Segment(
                id = if (seg.seq > 0L) "seg_${seg.seq}" else "seg_${seg.order}_${seg.createdAt}",
                seq = seg.seq,
                kind = normKind,
                text = seg.text.trim(),
                createdAt = seg.createdAt,
                order = seg.order,
                isActive = false,
            )
            entries.add(
                RawTimelineEntry(
                    sortOrder = if (useOrder && seg.order > 0L) seg.order else 0L,
                    sortCreatedAt = if (seg.createdAt > 0L) seg.createdAt else 0L,
                    typeRank = 0,
                    seq = seg.seq,
                    segment = item,
                ),
            )
        }
    }

    for (i in 0 until rawSteps.size) {
        val step = rawSteps[i]
        if (step.tool.isBlank()) continue
        entries.add(
            RawTimelineEntry(
                sortOrder = if (useOrder && step.order > 0L) step.order else 0L,
                sortCreatedAt = if (step.createdAt > 0L) step.createdAt else 0L,
                typeRank = 1,
                seq = step.seq,
                step = step,
            ),
        )
    }

    if (activeText.isNotEmpty()) {
        val activeItem = LiveTimelineItem.Segment(
            id = if (activeSeq > 0L) "seg_$activeSeq" else "seg_active",
            seq = activeSeq,
            kind = activeKind,
            text = activeText,
            createdAt = liveTurn.startedAt,
            order = liveTurn.interimOrder,
            isActive = true,
        )
        entries.add(
            RawTimelineEntry(
                sortOrder = if (useOrder) {
                    if (liveTurn.interimOrder > 0L) liveTurn.interimOrder else Long.MAX_VALUE
                } else {
                    0L
                },
                sortCreatedAt = if (useOrder && liveTurn.interimOrder > 0L) {
                    liveTurn.startedAt.coerceAtLeast(0L)
                } else {
                    Long.MAX_VALUE
                },
                typeRank = 2,
                seq = activeSeq,
                segment = activeItem,
            ),
        )
    }

    if (entries.isEmpty()) return emptyList()

    if (entries.size > 1) {
        val cmp = if (useOrder) RAW_TIMELINE_ORDER_CMP else RAW_TIMELINE_TIME_CMP
        var alreadySorted = true
        for (i in 1 until entries.size) {
            if (cmp.compare(entries[i - 1], entries[i]) > 0) {
                alreadySorted = false
                break
            }
        }
        if (!alreadySorted) {
            entries.sortWith(cmp)
        }
    }
    val sorted = entries

    val out = ArrayList<LiveTimelineItem>(sorted.size)
    val pendingSteps = mutableListOf<LiveTurnStep>()

    fun flushPendingSteps() {
        if (pendingSteps.isEmpty()) return
        val burstSteps = pendingSteps.toList()
        val first = burstSteps.first()
        val chips = aggregateToolChips(burstSteps)
        if (chips.isNotEmpty()) {
            out.add(
                LiveTimelineItem.ToolBurst(
                    id = "tools_${first.order}_${first.seq}",
                    steps = burstSteps,
                    chips = chips,
                    createdAt = first.createdAt,
                    order = first.order,
                ),
            )
        }
        pendingSteps.clear()
    }

    for (entry in sorted) {
        if (entry.step != null) {
            pendingSteps.add(entry.step)
        } else if (entry.segment != null) {
            flushPendingSteps()
            out.add(entry.segment)
        }
    }
    flushPendingSteps()
    return out
}

/**
 * Memoizable structural snapshot of a LiveTurn's archived segments and tool bursts,
 * decoupled from high-frequency active prose text drip.
 */
@Immutable
internal data class LiveTurnStaticTimeline(
    val items: List<LiveTimelineItem>,
    val activeSeq: Long,
    val activeKind: String,
    val activeOrder: Long,
    val activeCreatedAt: Long,
    val useOrder: Boolean,
    val activeInsertIdx: Int,
    val hasSegment: Boolean = false,
)

internal fun buildLiveTurnStaticTimeline(liveTurn: LiveTurn): LiveTurnStaticTimeline {
    val rawSegments = liveTurn.segments
    val rawSteps = liveTurnStepsFromStatus(liveTurn)
    var nonBlankSegCount = 0
    var maxSegSeq = 0L
    if (rawSegments != null) {
        for (i in 0 until rawSegments.size) {
            val seg = rawSegments[i]
            if (seg.text.isNotBlank()) {
                nonBlankSegCount += 1
                if (seg.seq > maxSegSeq) maxSegSeq = seg.seq
            }
        }
    }
    val activeKind = liveTurn.interimKind?.trim().orEmpty().ifEmpty { "prose" }
    val activeSeq = if (liveTurn.segmentSeq > 0L) liveTurn.segmentSeq else maxSegSeq + 1L
    val skipSeq = if (liveTurn.segmentSeq > 0L) liveTurn.segmentSeq else -1L

    var useOrder = liveTurn.interimOrder > 0L
    if (!useOrder && rawSegments != null && nonBlankSegCount > 0) {
        for (i in 0 until rawSegments.size) {
            val seg = rawSegments[i]
            if (seg.text.isBlank()) continue
            if (skipSeq > 0L && seg.seq == skipSeq) continue
            if (seg.order > 0L) { useOrder = true; break }
        }
    }
    if (!useOrder) {
        for (i in 0 until rawSteps.size) {
            val step = rawSteps[i]
            if (step.tool.isNotBlank() && step.order > 0L) { useOrder = true; break }
        }
    }

    val entries = ArrayList<RawTimelineEntry>(nonBlankSegCount + rawSteps.size)
    var addedSegCount = 0
    if (rawSegments != null && nonBlankSegCount > 0) {
        for (i in 0 until rawSegments.size) {
            val seg = rawSegments[i]
            if (seg.text.isBlank()) continue
            if (skipSeq > 0L && seg.seq == skipSeq) continue
            addedSegCount += 1
            val normKind = seg.kind.trim().ifEmpty { "prose" }
            val item = LiveTimelineItem.Segment(
                id = if (seg.seq > 0L) "seg_${seg.seq}" else "seg_${seg.order}_${seg.createdAt}",
                seq = seg.seq,
                kind = normKind,
                text = seg.text.trim(),
                createdAt = seg.createdAt,
                order = seg.order,
                isActive = false,
            )
            entries.add(
                RawTimelineEntry(
                    sortOrder = if (useOrder && seg.order > 0L) seg.order else 0L,
                    sortCreatedAt = if (seg.createdAt > 0L) seg.createdAt else 0L,
                    typeRank = 0,
                    seq = seg.seq,
                    segment = item,
                ),
            )
        }
    }
    for (i in 0 until rawSteps.size) {
        val step = rawSteps[i]
        if (step.tool.isBlank()) continue
        entries.add(
            RawTimelineEntry(
                sortOrder = if (useOrder && step.order > 0L) step.order else 0L,
                sortCreatedAt = if (step.createdAt > 0L) step.createdAt else 0L,
                typeRank = 1,
                seq = step.seq,
                step = step,
            ),
        )
    }

    if (entries.isEmpty()) {
        return LiveTurnStaticTimeline(
            items = emptyList(),
            activeSeq = activeSeq,
            activeKind = activeKind,
            activeOrder = liveTurn.interimOrder,
            activeCreatedAt = liveTurn.startedAt,
            useOrder = useOrder,
            activeInsertIdx = 0,
        )
    }

    val cmp = if (useOrder) RAW_TIMELINE_ORDER_CMP else RAW_TIMELINE_TIME_CMP
    if (entries.size > 1) {
        var alreadySorted = true
        for (i in 1 until entries.size) {
            if (cmp.compare(entries[i - 1], entries[i]) > 0) {
                alreadySorted = false
                break
            }
        }
        if (!alreadySorted) entries.sortWith(cmp)
    }

    val activeSortOrder = if (useOrder) {
        if (liveTurn.interimOrder > 0L) liveTurn.interimOrder else Long.MAX_VALUE
    } else {
        0L
    }
    val activeSortCreatedAt = if (useOrder && liveTurn.interimOrder > 0L) {
        liveTurn.startedAt.coerceAtLeast(0L)
    } else {
        Long.MAX_VALUE
    }
    val activeEntry = RawTimelineEntry(
        sortOrder = activeSortOrder,
        sortCreatedAt = activeSortCreatedAt,
        typeRank = 2,
        seq = activeSeq,
    )

    val out = ArrayList<LiveTimelineItem>(entries.size)
    val pendingSteps = mutableListOf<LiveTurnStep>()
    var activeInsertIdx = -1

    fun flushPendingSteps() {
        if (pendingSteps.isEmpty()) return
        val burstSteps = pendingSteps.toList()
        val first = burstSteps.first()
        val chips = aggregateToolChips(burstSteps)
        if (chips.isNotEmpty()) {
            out.add(
                LiveTimelineItem.ToolBurst(
                    id = "tools_${first.order}_${first.seq}",
                    steps = burstSteps,
                    chips = chips,
                    createdAt = first.createdAt,
                    order = first.order,
                ),
            )
        }
        pendingSteps.clear()
    }

    for (entry in entries) {
        if (activeInsertIdx < 0 && cmp.compare(activeEntry, entry) < 0) {
            flushPendingSteps()
            activeInsertIdx = out.size
        }
        if (entry.step != null) {
            pendingSteps.add(entry.step)
        } else if (entry.segment != null) {
            flushPendingSteps()
            out.add(entry.segment)
        }
    }
    flushPendingSteps()
    if (activeInsertIdx < 0) activeInsertIdx = out.size

    return LiveTurnStaticTimeline(
        items = out,
        activeSeq = activeSeq,
        activeKind = activeKind,
        activeOrder = liveTurn.interimOrder,
        activeCreatedAt = liveTurn.startedAt,
        useOrder = useOrder,
        activeInsertIdx = activeInsertIdx,
        hasSegment = addedSegCount > 0,
    )
}

internal fun resolveLiveTurnTimeline(
    staticTimeline: LiveTurnStaticTimeline,
    activeTextRaw: String?,
    fallbackText: String?,
): List<LiveTimelineItem> {
    val rawActiveText = activeTextRaw?.trim().orEmpty().ifEmpty {
        if (!staticTimeline.hasSegment) fallbackText?.trim().orEmpty() else ""
    }
    val activeText = if (staticTimeline.activeKind == "prose" && isNoReplyMarker(rawActiveText)) "" else rawActiveText
    if (activeText.isEmpty()) return staticTimeline.items
    val activeItem = LiveTimelineItem.Segment(
        id = if (staticTimeline.activeSeq > 0L) "seg_${staticTimeline.activeSeq}" else "seg_active",
        seq = staticTimeline.activeSeq,
        kind = staticTimeline.activeKind,
        text = activeText,
        createdAt = staticTimeline.activeCreatedAt,
        order = staticTimeline.activeOrder,
        isActive = true,
    )
    val base = staticTimeline.items
    if (base.isEmpty()) return listOf(activeItem)
    val insertAt = staticTimeline.activeInsertIdx.coerceIn(0, base.size)
    val out = ArrayList<LiveTimelineItem>(base.size + 1)
    if (insertAt == base.size) {
        out.addAll(base)
        out.add(activeItem)
    } else {
        for (i in 0 until insertAt) out.add(base[i])
        out.add(activeItem)
        for (i in insertAt until base.size) out.add(base[i])
    }
    return out
}

internal fun filterLiveTimelineItems(
    items: List<LiveTimelineItem>,
    showThinking: Boolean,
): List<LiveTimelineItem> {
    if (showThinking) return items
    var hasThought = false
    for (i in items.indices) {
        val item = items[i]
        if (item is LiveTimelineItem.Segment && item.kind == "thought") {
            hasThought = true
            break
        }
    }
    if (!hasThought) return items
    val out = ArrayList<LiveTimelineItem>(items.size)
    for (i in items.indices) {
        val item = items[i]
        if (item is LiveTimelineItem.Segment && item.kind == "thought") continue
        out.add(item)
    }
    return out
}

internal fun visibleLiveTimelineItems(
    items: List<LiveTimelineItem>,
    expanded: Boolean,
    showThinking: Boolean = true,
): List<LiveTimelineItem> {
    val scoped = filterLiveTimelineItems(items, showThinking = showThinking)
    if (expanded || scoped.size <= 1) return scoped
    val lastIdx = scoped.lastIndex
    var pairedThoughtIdx = -1
    if (scoped[lastIdx] is LiveTimelineItem.ToolBurst) {
        for (i in lastIdx - 1 downTo 0) {
            val item = scoped[i]
            if (item is LiveTimelineItem.Segment) {
                if (item.kind == "thought") {
                    pairedThoughtIdx = i
                }
                break
            }
        }
    }
    var allVisible = true
    for (idx in 0 until lastIdx) {
        val item = scoped[idx]
        val isProse = item is LiveTimelineItem.Segment && item.kind != "thought"
        if (!isProse && idx != pairedThoughtIdx) {
            allVisible = false
            break
        }
    }
    if (allVisible) return scoped
    val out = ArrayList<LiveTimelineItem>(scoped.size)
    for (idx in 0..lastIdx) {
        val item = scoped[idx]
        val isProse = item is LiveTimelineItem.Segment && item.kind != "thought"
        if (isProse || idx == lastIdx || idx == pairedThoughtIdx) {
            out.add(item)
        }
    }
    return out
}

internal fun mergeTaskToolEvent(
    existing: List<BotTaskEvent>,
    taskId: String,
    p: JsonObject,
    nowMs: Long = System.currentTimeMillis(),
): List<BotTaskEvent> {
    val rawSeq = p.numField("seq", 0L)
    val tool = p.strField("tool")
    if (tool.isEmpty() && rawSeq <= 0L) return existing
    val lastSeq = existing.lastOrNull()?.seq ?: 0L
    val seq = if (rawSeq > 0L) rawSeq else {
        if (existing.isEmpty()) 1L else maxOf(lastSeq, existing.maxOf { it.seq }) + 1L
    }
    val createdAtMs = p.positiveNumField("createdAt", nowMs)
    val createdAt = if (createdAtMs > 0L) Instant.ofEpochMilli(createdAtMs).toString() else null
    val ev = BotTaskEvent(
        seq = seq,
        taskId = taskId,
        botId = p.strField("botId").ifEmpty { existing.firstOrNull()?.botId.orEmpty() },
        eventType = "tool_use",
        payload = p,
        createdAt = createdAt,
    )
    if (existing.isEmpty()) return listOf(ev)
    if (seq > lastSeq) {
        var monotonicTail = true
        for (i in existing.lastIndex - 1 downTo 0) {
            if (existing[i].seq >= seq) {
                monotonicTail = false
                break
            }
            if (existing[i].seq <= lastSeq) break
        }
        if (monotonicTail) {
            return ArrayList<BotTaskEvent>(existing.size + 1).apply {
                addAll(existing)
                add(ev)
            }
        }
    }
    var dupeIdx = -1
    for (i in existing.lastIndex downTo 0) {
        if (existing[i].seq == seq) {
            dupeIdx = i
            break
        }
    }
    if (dupeIdx >= 0) {
        if (existing[dupeIdx].eventType == "tool_use") return existing
        val tailSeq = (existing.maxOfOrNull { it.seq } ?: 0L) + 1L
        return ArrayList<BotTaskEvent>(existing.size + 1).apply {
            addAll(existing)
            add(ev.copy(seq = tailSeq))
        }
    }
    var insertAt = existing.size
    while (insertAt > 0 && existing[insertAt - 1].seq > seq) {
        insertAt -= 1
    }
    return ArrayList<BotTaskEvent>(existing.size + 1).apply {
        addAll(existing)
        add(insertAt, ev)
    }
}

internal fun PebbleStore.mergeLiveTurnFromStatus(botId: String, live: LiveTurn?) {
    val prevTurnId = liveTurns[botId]?.turnId.orEmpty()
    val merged = mergeLiveTurnStatus(liveTurns[botId], live)
    if (merged == null) {
        clearLiveTurn(botId)
    } else {
        liveTurns[botId] = merged
        val switchedTurn = prevTurnId.isNotEmpty() && merged.turnId.isNotEmpty() && prevTurnId != merged.turnId
        if (switchedTurn) {
            clearLiveProseExpandedKeysForTurn(expandedBubbleIds, liveTurnProseTurnKey(prevTurnId, botId))
        }
        val lt = merged.lastTool?.takeIf { it.isNotEmpty() }
        if (lt != null) {
            if (tools[botId] != lt) tools[botId] = lt
        } else if (switchedTurn) {
            tools.remove(botId)
        }
    }
}

internal fun reconcileLiveTurnsFromBots(
    liveTurns: MutableMap<String, LiveTurn>,
    tools: MutableMap<String, String>,
    list: List<BotStatus>,
) {
    if (liveTurns.isNotEmpty()) {
        val validIds = HashSet<String>(list.size * 2)
        for (i in list.indices) validIds.add(list[i].id)
        var stale: ArrayList<String>? = null
        for (k in liveTurns.keys) {
            if (k !in validIds) {
                if (stale == null) stale = ArrayList(4)
                stale.add(k)
            }
        }
        if (stale != null) {
            for (i in stale.indices) {
                val id = stale[i]
                liveTurns.remove(id)
                tools.remove(id)
            }
        }
    }
    for (i in list.indices) {
        val st = list[i]
        val id = st.id
        if (st.isBusy && !st.compacting && st.liveTurn != null) {
            val existing = liveTurns[id]
            val prevTurnId = existing?.turnId.orEmpty()
            val merged = mergeLiveTurnStatus(existing, st.liveTurn)
            if (merged == null) {
                if (existing != null) liveTurns.remove(id)
            } else {
                if (existing != merged) {
                    liveTurns[id] = merged
                }
                val switchedTurn = prevTurnId.isNotEmpty() && merged.turnId.isNotEmpty() && prevTurnId != merged.turnId
                val lt = merged.lastTool?.takeIf { it.isNotEmpty() }
                if (lt != null) {
                    if (tools[id] != lt) tools[id] = lt
                } else if (switchedTurn && tools.containsKey(id)) {
                    tools.remove(id)
                }
            }
        } else {
            if (liveTurns.containsKey(id)) liveTurns.remove(id)
            if ((!st.isBusy || st.compacting) && tools.containsKey(id)) {
                tools.remove(id)
            }
        }
    }
}

internal fun PebbleStore.syncLiveTurnsFromBots(list: List<BotStatus>) {
    if (liveTurns.isNotEmpty()) {
        val statusById = HashMap<String, BotStatus>(list.size * 2)
        for (i in list.indices) statusById[list[i].id] = list[i]
        for (botId in liveTurns.keys) {
            val existing = liveTurns[botId] ?: continue
            val st = statusById[botId]
            val willClear = st == null || !st.isBusy || st.compacting || st.liveTurn == null
            if (willClear) {
                val durableAssistant = if (st != null && !st.isBusy) {
                    findDurableAssistantForLiveTurn(msgs[botId].orEmpty(), existing)
                } else {
                    null
                }
                carryOverLiveProseExpandedState(expandedBubbleIds, botId, existing, durableAssistant, clearLiveKeys = true)
            } else if (st.liveTurn.turnId.isNotEmpty() && existing.turnId.isNotEmpty() && st.liveTurn.turnId != existing.turnId) {
                clearLiveProseExpandedKeysForTurn(expandedBubbleIds, liveTurnProseTurnKey(existing.turnId, botId))
            }
        }
    }
    reconcileLiveTurnsFromBots(liveTurns, tools, list)
}

internal fun reduceTurnSteeredEvent(
    existing: LiveTurn?,
    p: JsonObject,
    nowMs: Long = System.currentTimeMillis(),
): LiveTurn? {
    if (p.strField("taskId").isNotEmpty()) return existing
    val nextAfterId = p.strField("afterMessageId").ifEmpty { p.strField("messageId") }.ifEmpty { null }
    val nextTurnId = p.strField("turnId")
    if (nextAfterId == null && nextTurnId.isEmpty()) return existing
    val inSessionId = p.strField("sessionId").ifEmpty { null }
    val inTurn = (p["turn"] as? JsonPrimitive)?.longOrNull?.toInt()
    if (existing != null && nextTurnId.isNotEmpty() && isStaleLiveTurnEvent(existing, nextTurnId, inSessionId, inTurn)) {
        return existing
    }
    val startedAt = p.positiveNumField("startedAt", nowMs)
    if (existing != null && isSameLiveTurnIdentity(existing, nextTurnId, inSessionId, inTurn, nextAfterId)) {
        return existing.copy(
            turnId = nextTurnId.ifEmpty { existing.turnId },
            sessionId = inSessionId ?: existing.sessionId,
            turn = inTurn ?: existing.turn,
            startedAt = if (existing.startedAt > 0L) existing.startedAt else startedAt,
            afterMessageId = nextAfterId ?: existing.afterMessageId,
        )
    }
    return LiveTurn(
        turnId = nextTurnId,
        sessionId = inSessionId ?: existing?.sessionId,
        turn = inTurn ?: existing?.turn,
        startedAt = startedAt,
        afterMessageId = nextAfterId ?: existing?.afterMessageId,
    )
}

internal fun PebbleStore.applyTurnSteeredEvent(botId: String, p: JsonObject) {
    if (p.strField("taskId").isNotEmpty()) return
    val prev = liveTurns[botId]
    val next = reduceTurnSteeredEvent(prev, p) ?: return
    if (next != prev) {
        liveTurns[botId] = next
    }
    if (prev != null && !isSameLiveTurnIdentity(prev, next.turnId, next.sessionId, next.turn, next.afterMessageId)) {
        clearLiveProseExpandedKeysForTurn(expandedBubbleIds, liveTurnProseTurnKey(prev.turnId, botId))
        tools.remove(botId)
    }
}

internal fun PebbleStore.applyToolUseEvent(botId: String, p: JsonObject) {
    val prevTurnId = liveTurns[botId]?.turnId.orEmpty()
    val next = reduceToolUseEvent(liveTurns[botId], p)
    liveTurns[botId] = next
    if (prevTurnId.isNotEmpty() && next.turnId.isNotEmpty() && prevTurnId != next.turnId) {
        clearLiveProseExpandedKeysForTurn(expandedBubbleIds, liveTurnProseTurnKey(prevTurnId, botId))
    }
}

internal fun PebbleStore.applyTurnChunkEvent(botId: String, p: JsonObject) {
    val prevTurnId = liveTurns[botId]?.turnId.orEmpty()
    val next = reduceTurnChunkEvent(liveTurns[botId], p) ?: return
    if (next != liveTurns[botId]) {
        liveTurns[botId] = next
    }
    if (prevTurnId.isNotEmpty() && next.turnId.isNotEmpty() && prevTurnId != next.turnId) {
        clearLiveProseExpandedKeysForTurn(expandedBubbleIds, liveTurnProseTurnKey(prevTurnId, botId))
    }
}

/**
 * Folds a burst of consecutive `turn_chunk` payloads into a single LiveTurn allocation
 * and a single StateFlow/KeyedStateMap write when chunks share turnId & segmentSeq.
 */
internal fun reduceTurnChunkBatch(
    existing: LiveTurn?,
    events: List<JsonObject>,
    nowMs: Long = System.currentTimeMillis(),
): LiveTurn? {
    if (events.isEmpty()) return existing
    if (events.size == 1) return reduceTurnChunkEvent(existing, events[0], nowMs)
    var cur = existing
    var i = 0
    while (i < events.size) {
        val first = events[i]
        val turnId = first.strField("turnId")
        val segSeq = first.numField("segmentSeq", 0L)
        val inText = first.strField("interimText")
        val inKind = first.strField("interimKind")
        val hasSegments = first["segments"] is JsonArray
        val canFold = turnId.isNotEmpty() && inText.isEmpty() && !hasSegments && (inKind.isEmpty() || inKind == "prose")
        if (!canFold) {
            cur = reduceTurnChunkEvent(cur, first, nowMs)
            i += 1
            continue
        }
        val firstTextOff = first.optNonNegIntField("textOffset")
        val firstInterimOff = first.optNonNegIntField("interimOffset")
        val firstChunkLen = first.strField("chunk").length
        var expectedTextOff = firstTextOff?.let { it + firstChunkLen }
        var expectedInterimOff = firstInterimOff?.let { it + firstChunkLen }
        var j = i + 1
        while (j < events.size) {
            val nxt = events[j]
            if (nxt.strField("turnId") != turnId ||
                nxt.numField("segmentSeq", 0L) != segSeq ||
                nxt.strField("interimText").isNotEmpty() ||
                nxt["segments"] is JsonArray
            ) break
            val nk = nxt.strField("interimKind")
            if (nk.isNotEmpty() && nk != "prose") break
            val nxtTextOff = nxt.optNonNegIntField("textOffset")
            val nxtInterimOff = nxt.optNonNegIntField("interimOffset")
            if ((firstTextOff == null) != (nxtTextOff == null) || (firstInterimOff == null) != (nxtInterimOff == null)) break
            if (expectedTextOff != null && nxtTextOff != expectedTextOff) break
            if (expectedInterimOff != null && nxtInterimOff != expectedInterimOff) break
            val nxtLen = nxt.strField("chunk").length
            if (expectedTextOff != null) expectedTextOff += nxtLen
            if (expectedInterimOff != null) expectedInterimOff += nxtLen
            j += 1
        }
        if (j - i == 1) {
            cur = reduceTurnChunkEvent(cur, first, nowMs)
        } else {
            val inSessionId = first.strField("sessionId").ifEmpty { null }
            val inTurn = (first["turn"] as? JsonPrimitive)?.longOrNull?.toInt()
            if (isStaleLiveTurnEvent(cur, turnId, inSessionId, inTurn)) {
                i = j
                continue
            }
            var totalLen = 0
            for (k in i until j) {
                totalLen += events[k].strField("chunk").length
            }
            val sb = StringBuilder(totalLen)
            for (k in i until j) {
                val ch = events[k].strField("chunk")
                if (ch.isNotEmpty()) sb.append(ch)
            }
            val foldedChunk = sb.toString()
            if (foldedChunk.isEmpty()) {
                cur = reduceTurnChunkEvent(cur, first, nowMs)
            } else {
                val startedAt = first.positiveNumField("startedAt", nowMs)
                val inOrder = first.numField("interimOrder", 0L)
                var batchAfterMsgId: String? = null
                for (k in i until j) {
                    val aid = events[k].strField("afterMessageId")
                    if (aid.isNotEmpty()) batchAfterMsgId = aid
                }
                val effKind = inKind.ifEmpty { "prose" }
                cur = if (cur != null && isSameLiveTurnIdentity(cur, turnId, inSessionId, inTurn, batchAfterMsgId)) {
                    val (merged, mergedTextOff) = mergeChunkWithUtf16Offset(
                        existing = cur.text.orEmpty(),
                        existingOffset = cur.textOffset,
                        chunk = foldedChunk,
                        chunkOffset = firstTextOff,
                        limit = MAX_LIVE_TEXT_CHARS,
                    )
                    mergeInterimFields(
                        existing = cur,
                        inSegSeq = segSeq,
                        inKind = effKind,
                        inText = null,
                        inSegments = null,
                        inPlan = null,
                        inInterimOrder = inOrder,
                        inInterimOffset = firstInterimOff,
                        deltaChunk = foldedChunk,
                        turnIdOverride = turnId,
                        sessionIdOverride = inSessionId ?: cur.sessionId,
                        turnOverride = inTurn ?: cur.turn,
                        startedAtOverride = if (cur.startedAt > 0L) cur.startedAt else startedAt,
                        afterMessageIdOverride = batchAfterMsgId ?: cur.afterMessageId,
                        textOverride = merged,
                        textOffsetOverride = mergedTextOff,
                    )
                } else {
                    val trimmed = foldedChunk.takeLast(MAX_LIVE_TEXT_CHARS)
                    val trimmedInterim = trimmed.trimStart().ifEmpty { null }
                    LiveTurn(
                        turnId = turnId,
                        sessionId = inSessionId,
                        turn = inTurn,
                        startedAt = startedAt,
                        afterMessageId = batchAfterMsgId,
                        text = trimmed,
                        segmentSeq = if (segSeq > 0L) segSeq else 1L,
                        interimKind = effKind,
                        interimText = trimmedInterim,
                        interimOrder = inOrder,
                        textOffset = firstTextOff?.let { it + foldedChunk.length },
                        interimOffset = firstInterimOff?.let {
                            if (trimmedInterim != null) maxOf(it + trimmedInterim.length, trimmedInterim.length) else it
                        },
                    )
                }
            }
        }
        i = j
    }
    return cur
}

internal fun PebbleStore.applyTurnChunkBatch(botId: String, events: List<JsonObject>) {
    val prev = liveTurns[botId]
    val next = reduceTurnChunkBatch(prev, events) ?: return
    if (next != prev) {
        liveTurns[botId] = next
    }
    val prevTurnId = prev?.turnId.orEmpty()
    if (prevTurnId.isNotEmpty() && next.turnId.isNotEmpty() && prevTurnId != next.turnId) {
        clearLiveProseExpandedKeysForTurn(expandedBubbleIds, liveTurnProseTurnKey(prevTurnId, botId))
    }
}

internal fun PebbleStore.applyTurnPlanEvent(botId: String, p: JsonObject) {
    val next = reduceTurnPlanEvent(liveTurns[botId], p) ?: return
    if (next != liveTurns[botId]) {
        liveTurns[botId] = next
    }
}

internal fun PebbleStore.applyTurnRetryEvent(botId: String, p: JsonObject) {
    val next = reduceTurnRetryEvent(liveTurns[botId], p) ?: return
    if (next != liveTurns[botId]) {
        liveTurns[botId] = next
    }
}

internal const val LIVE_PROSE_EXPAND_PREFIX = "live_prose:"

internal fun liveTurnProseTurnKey(turnId: String, botId: String): String =
    turnId.ifEmpty { "live_$botId" }

internal fun liveProseBubbleExpandKey(turnKey: String, segmentId: String): String =
    "$LIVE_PROSE_EXPAND_PREFIX$turnKey|$segmentId"

internal fun trailingLiveProseSegment(
    liveTurn: LiveTurn,
    targetAssistantBody: String? = null,
): LiveTimelineItem.Segment? {
    val staticTimeline = buildLiveTurnStaticTimeline(liveTurn)
    val timeline = resolveLiveTurnTimeline(staticTimeline, liveTurn.interimText, liveTurn.text)
    if (timeline.isEmpty()) return null
    val last = timeline.last()
    if (last is LiveTimelineItem.Segment && last.kind != "thought") {
        return last
    }
    val trimmedTarget = targetAssistantBody?.trim().orEmpty()
    if (trimmedTarget.isEmpty()) return null
    for (i in timeline.lastIndex downTo 0) {
        val item = timeline[i]
        if (item is LiveTimelineItem.Segment && item.kind != "thought") {
            return if (item.text.trim() == trimmedTarget) item else null
        }
    }
    return null
}

internal fun clearLiveProseExpandedKeysForTurn(
    expandedBubbleIds: MutableMap<String, Boolean>,
    turnKey: String,
) {
    if (turnKey.isEmpty() || expandedBubbleIds.isEmpty()) return
    val prefix = "$LIVE_PROSE_EXPAND_PREFIX$turnKey|"
    var toRemove: ArrayList<String>? = null
    for (k in expandedBubbleIds.keys) {
        if (k.startsWith(prefix)) {
            if (toRemove == null) toRemove = ArrayList(2)
            toRemove.add(k)
        }
    }
    if (toRemove != null) {
        for (i in toRemove.indices) {
            expandedBubbleIds.remove(toRemove[i])
        }
    }
}

internal fun carryOverLiveProseExpandedState(
    expandedBubbleIds: MutableMap<String, Boolean>,
    botId: String,
    liveTurn: LiveTurn?,
    targetAssistant: ChatMessage?,
    clearLiveKeys: Boolean = true,
): Boolean {
    if (liveTurn == null) return false
    val turnKey = liveTurnProseTurnKey(liveTurn.turnId, botId)
    val fallbackKey = "live_$botId"
    var carriedOver = false
    val targetId = targetAssistant?.id?.takeIf { it.isNotEmpty() }
    if (targetId != null) {
        val trailingProse = trailingLiveProseSegment(liveTurn, targetAssistant.body)
        if (trailingProse != null) {
            val primaryKey = liveProseBubbleExpandKey(turnKey, trailingProse.id)
            val isExpanded = expandedBubbleIds[primaryKey] == true ||
                (turnKey != fallbackKey && expandedBubbleIds[liveProseBubbleExpandKey(fallbackKey, trailingProse.id)] == true)
            if (isExpanded) {
                expandedBubbleIds[targetId] = true
                carriedOver = true
            }
        }
    }
    if (clearLiveKeys) {
        clearLiveProseExpandedKeysForTurn(expandedBubbleIds, turnKey)
        if (turnKey != fallbackKey) {
            clearLiveProseExpandedKeysForTurn(expandedBubbleIds, fallbackKey)
        }
    }
    return carriedOver
}

internal fun PebbleStore.clearLiveTurn(botId: String) {
    val prev = liveTurns.remove(botId)
    if (prev != null) {
        clearLiveProseExpandedKeysForTurn(expandedBubbleIds, liveTurnProseTurnKey(prev.turnId, botId))
    }
    clearLiveProseExpandedKeysForTurn(expandedBubbleIds, "live_$botId")
}
