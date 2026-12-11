package ai.pebble.android.data

import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.decodeFromJsonElement
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.longOrNull
import java.time.Instant

internal const val MAX_LIVE_TEXT_CHARS = 65_536

internal fun JsonObject.numField(key: String, fallback: Long = 0L): Long =
    this[key]?.jsonPrimitive?.longOrNull ?: fallback

internal fun JsonObject.positiveNumField(key: String, fallback: Long): Long =
    this[key]?.jsonPrimitive?.longOrNull?.takeIf { it > 0L } ?: fallback

internal fun JsonObject.strField(key: String): String =
    runCatching { this[key]?.jsonPrimitive?.content }.getOrNull().orEmpty()

/** Parse a [LiveTurn] out of an SSE payload object (bot_status.liveTurn). */
internal fun JsonObject.liveTurnField(key: String): LiveTurn? {
    val obj = this[key] as? JsonObject ?: return null
    return runCatching { HubJson.decodeFromJsonElement<LiveTurn>(obj) }.getOrNull()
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
    return live.copy(
        steps = steps,
        toolCount = maxOf(live.toolCount, steps.size),
        lastTool = live.lastTool?.takeIf { it.isNotEmpty() }
            ?: steps.lastOrNull()?.tool?.takeIf { it.isNotEmpty() },
        text = live.text.orEmpty().takeLast(MAX_LIVE_TEXT_CHARS),
    )
}

/**
 * Pure monotonic merge of a `BotStatus.liveTurn` snapshot into existing SSE state.
 * For the same `turnId`, an older status snapshot never regresses newer SSE steps,
 * tool count, or streamed text.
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
    return existing.copy(
        sessionId = normalized.sessionId ?: existing.sessionId,
        turn = normalized.turn ?: existing.turn,
        startedAt = if (normalized.startedAt > 0L) normalized.startedAt else existing.startedAt,
        steps = mergedSteps,
        tools = normalized.tools ?: existing.tools,
        toolCount = mergedToolCount,
        lastTool = mergedLastTool,
        text = mergedText,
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

/** Pure reducer for an SSE `tool_use` payload into a bot's live turn state. */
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
    if (sameTurn) {
        val nextSteps = when {
            tool.isEmpty() -> prevSteps
            rawSeq > 0L && prevSteps.any { it.seq == rawSeq } -> prevSteps
            else -> (prevSteps + step).sortedBy { it.seq }
        }
        val payloadCount = p.numField("toolCount", 0L).toInt().coerceAtLeast(0)
        return existing.copy(
            turnId = turnId.ifEmpty { existing.turnId },
            sessionId = p.strField("sessionId").ifEmpty { existing.sessionId.orEmpty() }.ifEmpty { null },
            turn = p["turn"]?.jsonPrimitive?.longOrNull?.toInt() ?: existing.turn,
            startedAt = if (existing.startedAt > 0L) existing.startedAt else startedAt,
            steps = nextSteps,
            toolCount = maxOf(existing.toolCount, payloadCount, nextSteps.size),
            lastTool = tool.ifEmpty { existing.lastTool.orEmpty() }.ifEmpty { null },
        )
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
    )
}

/** Pure reducer for an SSE `turn_chunk` payload into a bot's live turn state. */
internal fun reduceTurnChunkEvent(
    existing: LiveTurn?,
    p: JsonObject,
    nowMs: Long = System.currentTimeMillis(),
): LiveTurn? {
    val turnId = p.strField("turnId")
    val chunk = p.strField("chunk")
    if (turnId.isEmpty() || chunk.isEmpty()) return existing
    val startedAt = p.positiveNumField("startedAt", nowMs)
    return if (existing != null && (existing.turnId == turnId || existing.turnId.isEmpty())) {
        val merged = (existing.text.orEmpty() + chunk).takeLast(MAX_LIVE_TEXT_CHARS)
        existing.copy(
            turnId = turnId,
            sessionId = p.strField("sessionId").ifEmpty { existing.sessionId.orEmpty() }.ifEmpty { null },
            turn = p["turn"]?.jsonPrimitive?.longOrNull?.toInt() ?: existing.turn,
            startedAt = if (existing.startedAt > 0L) existing.startedAt else startedAt,
            text = merged,
        )
    } else {
        LiveTurn(
            turnId = turnId,
            sessionId = p.strField("sessionId").ifEmpty { null },
            turn = p["turn"]?.jsonPrimitive?.longOrNull?.toInt(),
            startedAt = startedAt,
            text = chunk.takeLast(MAX_LIVE_TEXT_CHARS),
        )
    }
}

/**
 * Pure helper to merge an SSE `task_tool_use` event into a task's event list.
 * Deduplicates strictly by exact positive `seq`, never suppressing identical consecutive tools.
 */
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
        // If a backend emits a turn-local seq colliding with an earlier non-tool event
        // (e.g. Turn 1 status seq=1), append after the current tail instead of overwriting it.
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

internal fun PebbleStore.syncLiveTurnsFromBots(list: List<BotStatus>) {
    val validIds = list.mapTo(HashSet(list.size)) { it.id }
    liveTurns.keys.toList().filter { it !in validIds }.forEach { liveTurns.remove(it) }
    for (st in list) {
        if (st.isBusy && st.liveTurn != null) {
            mergeLiveTurnFromStatus(st.id, st.liveTurn)
        } else if (!st.isBusy) {
            liveTurns.remove(st.id)
        }
    }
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

internal fun PebbleStore.clearLiveTurn(botId: String) {
    liveTurns.remove(botId)
}
