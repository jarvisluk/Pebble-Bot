package ai.pebble.android.data

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.decodeFromJsonElement
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.longOrNull
import java.time.Instant

internal const val MAX_LIVE_TEXT_CHARS = 65_536
internal const val MAX_LIVE_SEGMENTS = 40

internal fun JsonObject.numField(key: String, fallback: Long = 0L): Long =
    this[key]?.jsonPrimitive?.longOrNull ?: fallback

internal fun JsonObject.positiveNumField(key: String, fallback: Long): Long =
    this[key]?.jsonPrimitive?.longOrNull?.takeIf { it > 0L } ?: fallback

internal fun JsonObject.strField(key: String): String =
    runCatching { this[key]?.jsonPrimitive?.content }.getOrNull().orEmpty()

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

private fun mergeLiveSegments(
    existing: List<LiveTurnSegment>?,
    incoming: List<LiveTurnSegment>?,
): List<LiveTurnSegment>? {
    val inc = incoming.orEmpty().filter { it.text.isNotBlank() }
    if (inc.isEmpty()) return existing
    val cur = existing.orEmpty()
    if (cur.isEmpty()) return inc.sortedBy { it.seq }.takeLast(MAX_LIVE_SEGMENTS)
    val bySeq = LinkedHashMap<Long, LiveTurnSegment>(cur.size + inc.size)
    for (seg in cur) bySeq[seg.seq] = seg
    for (seg in inc) bySeq[seg.seq] = seg
    return bySeq.values.sortedBy { it.seq }.takeLast(MAX_LIVE_SEGMENTS)
}

private fun mergeInterimFields(
    existing: LiveTurn,
    inSegSeq: Long,
    inKind: String?,
    inText: String?,
    inSegments: List<LiveTurnSegment>?,
    inPlan: LiveTurnPlan?,
    deltaChunk: String = "",
): LiveTurn {
    val normKind = inKind?.trim().orEmpty()
    val normText = inText.orEmpty()
    var nextSeq = existing.segmentSeq
    var nextKind = existing.interimKind
    var nextText = existing.interimText

    if (inSegSeq > existing.segmentSeq) {
        nextSeq = inSegSeq
        if (normKind.isNotEmpty()) nextKind = normKind
        nextText = when {
            normText.isNotEmpty() -> normText
            nextKind == "prose" && deltaChunk.isNotEmpty() -> deltaChunk.trimStart().take(MAX_LIVE_TEXT_CHARS)
            else -> ""
        }
    } else if (inSegSeq == existing.segmentSeq && inSegSeq > 0L) {
        if (normKind.isNotEmpty() && nextKind.isNullOrEmpty()) nextKind = normKind
        val curText = existing.interimText.orEmpty()
        if (normText.length >= curText.length && normText != curText) {
            nextText = normText
        } else if (normKind == "thought" && normText.isNotEmpty() && normText != curText) {
            nextText = normText
        } else if (nextKind == "prose" && normText.isEmpty() && deltaChunk.isNotEmpty()) {
            nextText = (curText + deltaChunk).take(MAX_LIVE_TEXT_CHARS)
        }
    } else if (existing.segmentSeq == 0L && (normText.isNotEmpty() || deltaChunk.isNotEmpty())) {
        nextSeq = if (inSegSeq > 0L) inSegSeq else 1L
        nextKind = normKind.ifEmpty { "prose" }
        nextText = normText.ifEmpty { deltaChunk.trimStart().take(MAX_LIVE_TEXT_CHARS) }
    }

    val mergedSegments = mergeLiveSegments(existing.segments, inSegments)
    val mergedPlan = inPlan?.takeIf { it.total > 0 } ?: existing.plan

    return existing.copy(
        segmentSeq = nextSeq,
        interimKind = nextKind,
        interimText = nextText,
        segments = mergedSegments,
        plan = mergedPlan,
    )
}

internal fun liveTurnStepsFromStatus(live: LiveTurn): List<LiveTurnStep> {
    val steps = live.steps
    if (!steps.isNullOrEmpty()) {
        return steps.filter { it.kind == "tool" || it.kind.isEmpty() }.mapIndexed { i, s ->
            s.copy(seq = if (s.seq > 0L) s.seq else (i + 1).toLong())
        }
    }
    val tools = live.tools ?: return emptyList()
    return tools.mapIndexed { i, tool ->
        LiveTurnStep(seq = (i + 1).toLong(), kind = "tool", tool = tool, createdAt = live.startedAt)
    }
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
        lastTool = live.lastTool?.takeIf { it.isNotEmpty() }
            ?: steps.lastOrNull()?.tool?.takeIf { it.isNotEmpty() },
        text = text,
        segmentSeq = segSeq,
        interimKind = interimKind,
        interimText = interimText,
        segments = live.segments?.filter { it.text.isNotBlank() }?.sortedBy { it.seq }?.takeLast(MAX_LIVE_SEGMENTS),
        plan = live.plan?.takeIf { it.total > 0 },
    )
}

/**
 * Pure monotonic merge of a `BotStatus.liveTurn` snapshot into existing SSE state.
 * For the same `turnId`, an older status snapshot never regresses newer SSE steps,
 * tool count, streamed text, or interim segments.
 */
internal fun mergeLiveTurnStatus(existing: LiveTurn?, incoming: LiveTurn?): LiveTurn? {
    if (incoming == null || incoming.turnId.isEmpty()) return null
    val normalized = liveTurnStateFromStatus(incoming)
    if (existing == null || existing.turnId != normalized.turnId) {
        return normalized
    }
    val existingSteps = existing.steps.orEmpty()
    val incomingSteps = normalized.steps.orEmpty()
    val mergedSteps = mergeLiveSteps(existingSteps, incomingSteps)
    val existingText = existing.text.orEmpty()
    val incomingText = normalized.text.orEmpty()
    val mergedText = if (incomingText.length > existingText.length) incomingText else existingText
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
    val base = existing.copy(
        sessionId = normalized.sessionId ?: existing.sessionId,
        turn = normalized.turn ?: existing.turn,
        startedAt = if (normalized.startedAt > 0L) normalized.startedAt else existing.startedAt,
        steps = mergedSteps,
        tools = normalized.tools ?: existing.tools,
        toolCount = mergedToolCount,
        lastTool = mergedLastTool,
        text = mergedText,
    )
    return mergeInterimFields(
        existing = base,
        inSegSeq = normalized.segmentSeq,
        inKind = normalized.interimKind,
        inText = normalized.interimText,
        inSegments = normalized.segments,
        inPlan = normalized.plan,
    )
}

private fun mergeLiveSteps(
    existing: List<LiveTurnStep>,
    incoming: List<LiveTurnStep>,
): List<LiveTurnStep> {
    if (incoming.isEmpty()) return existing
    if (existing.isEmpty()) return incoming
    val bySeq = LinkedHashMap<Long, LiveTurnStep>(existing.size + incoming.size)
    val unsequenced = mutableListOf<LiveTurnStep>()
    for (s in existing) {
        if (s.seq > 0L) bySeq[s.seq] = s else unsequenced.add(s)
    }
    for (s in incoming) {
        if (s.seq > 0L) {
            if (!bySeq.containsKey(s.seq)) bySeq[s.seq] = s
        } else {
            unsequenced.add(s)
        }
    }
    val sequenced = bySeq.values.sortedBy { it.seq }
    return if (unsequenced.isEmpty()) sequenced else sequenced + unsequenced
}

internal fun reduceToolUseEvent(
    existing: LiveTurn?,
    p: JsonObject,
    nowMs: Long = System.currentTimeMillis(),
): LiveTurn {
    val tool = p.strField("tool")
    val turnId = p.strField("turnId")
    val sameTurn = existing != null && (turnId.isEmpty() || existing.turnId.isEmpty() || turnId == existing.turnId)
    val rawSeq = p.numField("seq", 0L)
    val prevSteps = if (sameTurn) existing.steps.orEmpty() else emptyList()
    val seq = if (rawSeq > 0L) rawSeq else (prevSteps.maxOfOrNull { it.seq } ?: 0L) + 1L
    val createdAt = p.positiveNumField("createdAt", nowMs)
    val startedFallback = if (sameTurn && existing.startedAt > 0L) existing.startedAt else createdAt
    val startedAt = p.positiveNumField("startedAt", startedFallback)
    val step = LiveTurnStep(
        seq = seq,
        kind = "tool",
        tool = tool,
        createdAt = createdAt,
    )
    val inSegSeq = p.numField("segmentSeq", 0L)
    val inKind = p.strField("interimKind").ifEmpty { null }
    val inText = p.strField("interimText").ifEmpty { null }
    val inSegments = p.segmentsField("segments")
    val inPlan = p.planField("plan")

    if (sameTurn) {
        val nextSteps = when {
            tool.isEmpty() -> prevSteps
            rawSeq > 0L && prevSteps.any { it.seq == rawSeq } -> prevSteps
            else -> (prevSteps + step).sortedBy { it.seq }
        }
        val payloadCount = p.numField("toolCount", 0L).toInt().coerceAtLeast(0)
        val base = existing.copy(
            turnId = turnId.ifEmpty { existing.turnId },
            sessionId = p.strField("sessionId").ifEmpty { existing.sessionId.orEmpty() }.ifEmpty { null },
            turn = p["turn"]?.jsonPrimitive?.longOrNull?.toInt() ?: existing.turn,
            startedAt = if (existing.startedAt > 0L) existing.startedAt else startedAt,
            steps = nextSteps,
            toolCount = maxOf(existing.toolCount, payloadCount, nextSteps.size),
            lastTool = tool.ifEmpty { existing.lastTool.orEmpty() }.ifEmpty { null },
        )
        return mergeInterimFields(base, inSegSeq, inKind, inText, inSegments, inPlan)
    }
    val initialSteps = if (tool.isEmpty()) emptyList() else listOf(step)
    val payloadCount = p.numField("toolCount", initialSteps.size.toLong()).toInt().coerceAtLeast(0)
    return LiveTurn(
        turnId = turnId,
        sessionId = p.strField("sessionId").ifEmpty { null },
        turn = p["turn"]?.jsonPrimitive?.longOrNull?.toInt(),
        startedAt = startedAt,
        steps = initialSteps,
        toolCount = maxOf(payloadCount, initialSteps.size),
        lastTool = tool.ifEmpty { null },
        text = "",
        segmentSeq = if (inSegSeq > 0L) inSegSeq else if (inText != null) 1L else 0L,
        interimKind = inKind ?: if (inText != null) "prose" else null,
        interimText = inText,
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
    val inSegments = p.segmentsField("segments")
    val hasInterim = inText != null || inSegSeq > 0L
    if (turnId.isEmpty() || (chunk.isEmpty() && !hasInterim)) return existing
    val startedAt = p.positiveNumField("startedAt", nowMs)

    return if (existing != null && (existing.turnId == turnId || existing.turnId.isEmpty())) {
        val merged = if (chunk.isNotEmpty()) {
            (existing.text.orEmpty() + chunk).takeLast(MAX_LIVE_TEXT_CHARS)
        } else {
            existing.text.orEmpty()
        }
        val base = existing.copy(
            turnId = turnId,
            sessionId = p.strField("sessionId").ifEmpty { existing.sessionId.orEmpty() }.ifEmpty { null },
            turn = p["turn"]?.jsonPrimitive?.longOrNull?.toInt() ?: existing.turn,
            startedAt = if (existing.startedAt > 0L) existing.startedAt else startedAt,
            text = merged,
        )
        val effText = if (!hasInterim && chunk.isNotEmpty()) merged.trim().ifEmpty { null } else inText
        val effKind = if (!hasInterim && chunk.isNotEmpty()) "prose" else inKind
        mergeInterimFields(base, inSegSeq, effKind, effText, inSegments, null, deltaChunk = chunk)
    } else {
        val trimmedChunk = chunk.takeLast(MAX_LIVE_TEXT_CHARS)
        val effText = inText ?: trimmedChunk.trim().ifEmpty { null }
        val effKind = inKind ?: if (effText != null) "prose" else null
        LiveTurn(
            turnId = turnId,
            sessionId = p.strField("sessionId").ifEmpty { null },
            turn = p["turn"]?.jsonPrimitive?.longOrNull?.toInt(),
            startedAt = startedAt,
            text = trimmedChunk,
            segmentSeq = if (inSegSeq > 0L) inSegSeq else if (effText != null) 1L else 0L,
            interimKind = effKind,
            interimText = effText,
            segments = inSegments,
        )
    }
}

/** Pure reducer for an SSE `turn_plan` payload into a bot's live turn state. */
internal fun reduceTurnPlanEvent(
    existing: LiveTurn?,
    p: JsonObject,
    nowMs: Long = System.currentTimeMillis(),
): LiveTurn? {
    val turnId = p.strField("turnId")
    val plan = p.planField("plan") ?: return existing
    if (turnId.isEmpty()) return existing
    val startedAt = p.positiveNumField("startedAt", nowMs)
    return if (existing != null && (existing.turnId == turnId || existing.turnId.isEmpty())) {
        existing.copy(
            turnId = turnId,
            sessionId = p.strField("sessionId").ifEmpty { existing.sessionId.orEmpty() }.ifEmpty { null },
            turn = p["turn"]?.jsonPrimitive?.longOrNull?.toInt() ?: existing.turn,
            startedAt = if (existing.startedAt > 0L) existing.startedAt else startedAt,
            plan = plan,
        )
    } else {
        LiveTurn(
            turnId = turnId,
            sessionId = p.strField("sessionId").ifEmpty { null },
            turn = p["turn"]?.jsonPrimitive?.longOrNull?.toInt(),
            startedAt = startedAt,
            plan = plan,
        )
    }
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
    val seq = if (rawSeq > 0L) rawSeq else (existing.maxOfOrNull { it.seq } ?: 0L) + 1L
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
    val out = existing.toMutableList()
    val dupeIdx = out.indexOfFirst { it.seq == seq }
    if (dupeIdx >= 0) {
        if (out[dupeIdx].eventType == "tool_use") return existing
        val tailSeq = (out.maxOfOrNull { it.seq } ?: 0L) + 1L
        out.add(ev.copy(seq = tailSeq))
        return out
    }
    val insertAt = out.indexOfFirst { it.seq > seq }.let { if (it >= 0) it else out.size }
    out.add(insertAt, ev)
    return out
}

internal fun PebbleStore.mergeLiveTurnFromStatus(botId: String, live: LiveTurn?) {
    val merged = mergeLiveTurnStatus(liveTurns[botId], live)
    if (merged == null) {
        liveTurns.remove(botId)
    } else {
        liveTurns[botId] = merged
        merged.lastTool?.takeIf { it.isNotEmpty() }?.let { lt ->
            if (tools[botId].isNullOrEmpty()) tools[botId] = lt
        }
    }
}

internal fun reconcileLiveTurnsFromBots(
    liveTurns: MutableMap<String, LiveTurn>,
    tools: MutableMap<String, String>,
    list: List<BotStatus>,
) {
    val validIds = list.mapTo(HashSet(list.size)) { it.id }
    liveTurns.keys.toList().filter { it !in validIds }.forEach {
        liveTurns.remove(it)
        tools.remove(it)
    }
    for (st in list) {
        if (st.isBusy && !st.compacting && st.liveTurn != null) {
            val merged = mergeLiveTurnStatus(liveTurns[st.id], st.liveTurn)
            if (merged == null) {
                liveTurns.remove(st.id)
            } else {
                liveTurns[st.id] = merged
                merged.lastTool?.takeIf { it.isNotEmpty() }?.let { lt ->
                    if (tools[st.id].isNullOrEmpty()) tools[st.id] = lt
                }
            }
        } else {
            liveTurns.remove(st.id)
            if (!st.isBusy || st.compacting) {
                tools.remove(st.id)
            }
        }
    }
}

internal fun PebbleStore.syncLiveTurnsFromBots(list: List<BotStatus>) {
    reconcileLiveTurnsFromBots(liveTurns, tools, list)
}

internal fun PebbleStore.applyToolUseEvent(botId: String, p: JsonObject) {
    liveTurns[botId] = reduceToolUseEvent(liveTurns[botId], p)
}

internal fun PebbleStore.applyTurnChunkEvent(botId: String, p: JsonObject) {
    val next = reduceTurnChunkEvent(liveTurns[botId], p) ?: return
    if (next != liveTurns[botId]) {
        liveTurns[botId] = next
    }
}

internal fun PebbleStore.applyTurnPlanEvent(botId: String, p: JsonObject) {
    val next = reduceTurnPlanEvent(liveTurns[botId], p) ?: return
    if (next != liveTurns[botId]) {
        liveTurns[botId] = next
    }
}

internal fun PebbleStore.clearLiveTurn(botId: String) {
    liveTurns.remove(botId)
}
