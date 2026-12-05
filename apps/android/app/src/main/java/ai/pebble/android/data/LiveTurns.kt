package ai.pebble.android.data

import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.decodeFromJsonElement
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.longOrNull

private const val MAX_LIVE_TEXT_CHARS = 20000

internal fun JsonObject.numField(key: String, fallback: Long = 0L): Long =
    this[key]?.jsonPrimitive?.longOrNull ?: fallback

internal fun JsonObject.strField(key: String): String =
    runCatching { this[key]?.jsonPrimitive?.content }.getOrNull().orEmpty()

/** Parse a [LiveTurn] out of a SSE payload object (tool_use extras / turn_chunk / bot_status.liveTurn). */
internal fun JsonObject.liveTurnField(key: String): LiveTurn? {
    val obj = this[key] as? JsonObject ?: return null
    return runCatching { HubJson.decodeFromJsonElement<LiveTurn>(obj) }.getOrNull()
}

/** Mirror of the web liveTurn.ts merge rules, adapted to Kotlin + in-place store updates. */
internal fun PebbleStore.mergeLiveTurnFromStatus(botId: String, live: LiveTurn?) {
    if (live == null || live.turnId.isEmpty()) {
        liveTurns.remove(botId)
        return
    }
    val existing = liveTurns[botId]
    if (existing != null && existing.turnId == live.turnId) {
        val steps = if (live.steps != null || live.tools != null) liveTurnStepsFromStatus(live) else existing.steps
        val text = live.text ?: existing.text
        val lastTool = live.lastTool?.takeIf { it.isNotEmpty() } ?: existing.lastTool
        liveTurns[botId] = existing.copy(
            sessionId = live.sessionId ?: existing.sessionId,
            turn = live.turn ?: existing.turn,
            startedAt = if (live.startedAt > 0) live.startedAt else existing.startedAt,
            steps = steps,
            toolCount = if (live.toolCount > 0) live.toolCount else steps.orEmpty().size,
            lastTool = lastTool,
            text = text,
        )
    } else {
        liveTurns[botId] = liveTurnStateFromStatus(live)
    }
}

internal fun liveTurnStepsFromStatus(live: LiveTurn): List<LiveTurnStep> {
    val steps = live.steps
    if (!steps.isNullOrEmpty()) {
        return steps.filter { it.kind == "tool" }.mapIndexed { i, s ->
            s.copy(seq = if (s.seq > 0) s.seq else i.toLong())
        }
    }
    val tools = live.tools ?: return emptyList()
    return tools.mapIndexed { i, tool ->
        LiveTurnStep(seq = i.toLong(), kind = "tool", tool = tool, createdAt = live.startedAt)
    }
}

internal fun liveTurnStateFromStatus(live: LiveTurn): LiveTurn {
    val steps = liveTurnStepsFromStatus(live)
    return live.copy(
        steps = steps,
        toolCount = if (live.toolCount > 0) live.toolCount else steps.size,
        lastTool = live.lastTool?.takeIf { it.isNotEmpty() }
            ?: steps.lastOrNull()?.tool.orEmpty().ifEmpty { live.lastTool },
        text = live.text.orEmpty(),
    )
}

/** Append a tool_use SSE payload into the live turn; a different turnId starts a fresh turn. */
internal fun PebbleStore.applyToolUseEvent(botId: String, p: JsonObject) {
    val tool = p.strField("tool")
    val turnId = p.strField("turnId")
    val existing = liveTurns[botId]
    val sameTurn = existing != null && (turnId.isEmpty() || turnId == existing.turnId)
    val seq = p.numField("seq", if (sameTurn) existing.steps.orEmpty().size.toLong() else 0L)
    val step = LiveTurnStep(
        seq = seq,
        kind = "tool",
        tool = tool,
        createdAt = p.numField("createdAt", System.currentTimeMillis()),
    )
    if (sameTurn && existing != null) {
        val steps = existing.steps.orEmpty()
        if (tool.isNotEmpty() && steps.any { it.seq == seq && it.tool == tool }) return
        val nextSteps = if (tool.isEmpty()) steps else steps + step
        liveTurns[botId] = existing.copy(
            steps = nextSteps,
            toolCount = p.numField("toolCount", nextSteps.size.toLong()).toInt().coerceAtLeast(0),
            lastTool = tool.ifEmpty { existing.lastTool.orEmpty() },
        )
    } else {
        liveTurns[botId] = LiveTurn(
            turnId = turnId,
            sessionId = p.strField("sessionId").ifEmpty { null },
            turn = p["turn"]?.jsonPrimitive?.longOrNull?.toInt(),
            startedAt = p.numField("startedAt", p.numField("createdAt", System.currentTimeMillis())),
            steps = if (tool.isEmpty()) emptyList() else listOf(step),
            toolCount = p.numField("toolCount", if (tool.isEmpty()) 0L else 1L).toInt().coerceAtLeast(0),
            lastTool = tool,
            text = "",
        )
    }
}

/** Append a turn_chunk SSE payload's text to the live turn. */
internal fun PebbleStore.applyTurnChunkEvent(botId: String, p: JsonObject) {
    val turnId = p.strField("turnId")
    val chunk = p.strField("chunk")
    if (turnId.isEmpty() || chunk.isEmpty()) return
    val existing = liveTurns[botId]
    if (existing != null && existing.turnId == turnId) {
        val merged = (existing.text.orEmpty() + chunk).takeLast(MAX_LIVE_TEXT_CHARS)
        if (merged != existing.text) {
            liveTurns[botId] = existing.copy(text = merged)
        }
    } else {
        liveTurns[botId] = LiveTurn(
            turnId = turnId,
            sessionId = p.strField("sessionId").ifEmpty { null },
            turn = p["turn"]?.jsonPrimitive?.longOrNull?.toInt(),
            startedAt = p.numField("startedAt"),
            text = chunk.takeLast(MAX_LIVE_TEXT_CHARS),
        )
    }
}

internal fun PebbleStore.clearLiveTurn(botId: String) {
    liveTurns.remove(botId)
}
