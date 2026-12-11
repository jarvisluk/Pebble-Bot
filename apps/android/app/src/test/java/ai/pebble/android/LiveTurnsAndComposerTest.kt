package ai.pebble.android

import ai.pebble.android.data.BotTask
import ai.pebble.android.data.BotTaskEvent
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.LiveTurn
import ai.pebble.android.data.LiveTurnStep
import ai.pebble.android.data.mergeLiveTurnStatus
import ai.pebble.android.data.mergeTaskToolEvent
import ai.pebble.android.data.reduceToolUseEvent
import ai.pebble.android.data.reduceTurnChunkEvent
import ai.pebble.android.ui.chat.insertImageTokensAtCursor
import ai.pebble.android.ui.chat.isImageFileName
import ai.pebble.android.ui.chat.removeImageTokenFromDraft
import ai.pebble.android.ui.desktop.buildLiveTaskSteps
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class LiveTurnsAndComposerTest {
    private fun jsonObj(raw: String): JsonObject = HubJson.parseToJsonElement(raw).jsonObject

    @Test
    fun mergeLiveTurnStatusIsMonotonicAndNeverRegressesNewerSseState() {
        val current = LiveTurn(
            turnId = "s1:3:1000",
            sessionId = "s1",
            turn = 3,
            startedAt = 1000L,
            steps = listOf(
                LiveTurnStep(seq = 1L, kind = "tool", tool = "read_file", createdAt = 1100L),
                LiveTurnStep(seq = 2L, kind = "tool", tool = "bash", createdAt = 1200L),
            ),
            toolCount = 2,
            lastTool = "bash",
            text = "Inspecting files and running tests...",
        )

        // Older status snapshot with fewer steps and shorter text must NOT regress SSE state.
        val stale = LiveTurn(
            turnId = "s1:3:1000",
            sessionId = "s1",
            turn = 3,
            startedAt = 1000L,
            steps = listOf(
                LiveTurnStep(seq = 1L, kind = "tool", tool = "read_file", createdAt = 1100L),
            ),
            toolCount = 1,
            lastTool = "read_file",
            text = "Inspecting",
        )
        val mergedStale = mergeLiveTurnStatus(current, stale)!!
        assertEquals(2, mergedStale.steps?.size)
        assertEquals(2, mergedStale.toolCount)
        assertEquals("bash", mergedStale.lastTool)
        assertEquals("Inspecting files and running tests...", mergedStale.text)

        // Newer status snapshot with additional step and longer text advances cleanly.
        val newer = stale.copy(
            steps = listOf(
                LiveTurnStep(seq = 1L, kind = "tool", tool = "read_file", createdAt = 1100L),
                LiveTurnStep(seq = 2L, kind = "tool", tool = "bash", createdAt = 1200L),
                LiveTurnStep(seq = 3L, kind = "tool", tool = "bash", createdAt = 1300L),
            ),
            toolCount = 3,
            lastTool = "bash",
            text = "Inspecting files and running tests... all green!",
        )
        val mergedNewer = mergeLiveTurnStatus(current, newer)!!
        assertEquals(3, mergedNewer.steps?.size)
        assertEquals(3, mergedNewer.toolCount)
        assertEquals("Inspecting files and running tests... all green!", mergedNewer.text)

        // Different turnId starts a fresh live turn.
        val nextTurn = LiveTurn(turnId = "s1:4:2000", startedAt = 2000L, lastTool = "grep", toolCount = 1)
        val switched = mergeLiveTurnStatus(current, nextTurn)!!
        assertEquals("s1:4:2000", switched.turnId)
        assertEquals("", switched.text)

        // Null clears live turn.
        assertNull(mergeLiveTurnStatus(current, null))
    }

    @Test
    fun reduceToolUseAndTurnChunkPreserveDuplicateConsecutiveToolsAndDedupBySeq() {
        val t1 = reduceToolUseEvent(
            existing = null,
            p = jsonObj("""{"botId":"b1","turnId":"t1","sessionId":"s1","turn":1,"seq":1,"tool":"bash","toolCount":1,"startedAt":1000,"createdAt":1050}"""),
            nowMs = 1050L,
        )
        assertEquals(1, t1.steps?.size)
        assertEquals("bash", t1.lastTool)

        // Exact same seq ignored (idempotent reconnect replay).
        val t1Dup = reduceToolUseEvent(
            existing = t1,
            p = jsonObj("""{"botId":"b1","turnId":"t1","seq":1,"tool":"bash","toolCount":1,"createdAt":1050}"""),
            nowMs = 1060L,
        )
        assertEquals(1, t1Dup.steps?.size)

        // Consecutive identical tool name with a NEW seq MUST be kept!
        val t2 = reduceToolUseEvent(
            existing = t1Dup,
            p = jsonObj("""{"botId":"b1","turnId":"t1","seq":2,"tool":"bash","toolCount":2,"createdAt":1100}"""),
            nowMs = 1100L,
        )
        assertEquals(2, t2.steps?.size)
        assertEquals(2, t2.toolCount)
        assertEquals(listOf("bash", "bash"), t2.steps?.map { it.tool })

        // Chunk appends seamlessly onto same turn.
        val withChunk = reduceTurnChunkEvent(
            existing = t2,
            p = jsonObj("""{"botId":"b1","turnId":"t1","chunk":"Running build\n","startedAt":1000}"""),
            nowMs = 1200L,
        )!!
        assertEquals("Running build\n", withChunk.text)
        assertEquals(2, withChunk.steps?.size)

        // Chunk arriving first with startedAt=0 must fall back to nowMs (never 0 / 55y elapsed).
        val zeroStartChunk = reduceTurnChunkEvent(
            existing = null,
            p = jsonObj("""{"botId":"b1","turnId":"t2","chunk":"Hello","startedAt":0}"""),
            nowMs = 1764720000000L,
        )!!
        assertEquals(1764720000000L, zeroStartChunk.startedAt)
        assertEquals("Hello", zeroStartChunk.text)
    }

    @Test
    fun mergeTaskToolEventAndBuildLiveTaskStepsKeepConsecutiveSameToolAndScopeToCurrentTurn() {
        var events = listOf(
            BotTaskEvent(seq = 1L, taskId = "tsk_1", botId = "b1", eventType = "tool_use", payload = JsonObject(mapOf("tool" to JsonPrimitive("read_file")))),
            BotTaskEvent(seq = 2L, taskId = "tsk_1", botId = "b1", eventType = "message", payload = JsonObject(mapOf("role" to JsonPrimitive("assistant"), "text" to JsonPrimitive("Turn 1 done")))),
            BotTaskEvent(seq = 3L, taskId = "tsk_1", botId = "b1", eventType = "message", payload = JsonObject(mapOf("role" to JsonPrimitive("user"), "text" to JsonPrimitive("Follow up")))),
        )
        events = mergeTaskToolEvent(
            events,
            "tsk_1",
            jsonObj("""{"taskId":"tsk_1","botId":"b1","seq":4,"tool":"bash","createdAt":1700000001000}"""),
        )
        events = mergeTaskToolEvent(
            events,
            "tsk_1",
            jsonObj("""{"taskId":"tsk_1","botId":"b1","seq":5,"tool":"bash","createdAt":1700000002000}"""),
        )
        // Duplicate seq=5 is ignored.
        events = mergeTaskToolEvent(
            events,
            "tsk_1",
            jsonObj("""{"taskId":"tsk_1","botId":"b1","seq":5,"tool":"bash","createdAt":1700000002000}"""),
        )

        val liveSteps = buildLiveTaskSteps(events)
        // Must only include current turn's tools (after seq=3 message) AND preserve consecutive bash calls.
        assertEquals(listOf("bash", "bash"), liveSteps.map { it.tool })
        assertEquals(listOf(4L, 5L), liveSteps.map { it.seq })

        // BotTask.liveText decodes cleanly when present and defaults to null when omitted.
        val taskWithLive = HubJson.decodeFromString<BotTask>(
            """{"id":"tsk_1","botId":"b1","kind":"worker","status":"running","liveText":"Streaming output"}""",
        )
        assertEquals("Streaming output", taskWithLive.liveText)
        val taskWithoutLive = HubJson.decodeFromString<BotTask>(
            """{"id":"tsk_2","botId":"b1","kind":"worker","status":"waiting"}""",
        )
        assertNull(taskWithoutLive.liveText)
    }

    @Test
    fun insertImageTokensAtCursorAndFileDetectionWork() {
        // Empty draft
        val (t1, c1) = insertImageTokensAtCursor("", 0, 0, startIndex = 1, count = 1)
        assertEquals("[Image #1] ", t1)
        assertEquals(t1.length, c1)

        // Middle of sentence inserts right at cursor with clean surrounding spaces
        val (t2, c2) = insertImageTokensAtCursor("check error please", 5, 5, startIndex = 1, count = 1)
        assertEquals("check [Image #1] error please", t2)
        assertEquals("check [Image #1]".length, c2)

        // Replacing a selection with multiple pasted/dropped images
        val (t3, c3) = insertImageTokensAtCursor("see HERE now", 4, 8, startIndex = 2, count = 2)
        assertEquals("see [Image #2] [Image #3] now", t3)
        assertEquals("see [Image #2] [Image #3]".length, c3)

        // Removing image #2 renumbers #3 -> #2
        assertEquals("see [Image #2] now", removeImageTokenFromDraft(t3, 2))

        // Image filename extension fallback
        assertTrue(isImageFileName("screenshot.PNG"))
        assertTrue(isImageFileName("photo.heic"))
        assertFalse(isImageFileName("report.pdf"))
        assertFalse(isImageFileName("README"))
    }
}
