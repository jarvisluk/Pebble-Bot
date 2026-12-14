package ai.pebble.android

import ai.pebble.android.data.BotTask
import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.BotTaskEvent
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.LiveTurn
import ai.pebble.android.data.LiveTurnStep
import ai.pebble.android.data.ToolSummaryCategory
import ai.pebble.android.data.aggregateToolChips
import ai.pebble.android.data.classifyToolName
import ai.pebble.android.data.formatToolSummary
import ai.pebble.android.data.mergeLiveTurnStatus
import ai.pebble.android.data.mergeTaskToolEvent
import ai.pebble.android.data.reconcileLiveTurnsFromBots
import ai.pebble.android.data.reduceToolUseEvent
import ai.pebble.android.data.reduceTurnChunkEvent
import ai.pebble.android.data.reduceTurnPlanEvent
import ai.pebble.android.ui.chat.TimelineEntry
import ai.pebble.android.ui.chat.findLiveTurnInsertIndex
import ai.pebble.android.ui.chat.insertImageTokensAtCursor
import ai.pebble.android.ui.chat.isImageFileName
import ai.pebble.android.ui.chat.orderMessagesForDisplay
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

        val nextTurn = LiveTurn(turnId = "s1:4:2000", startedAt = 2000L, lastTool = "grep", toolCount = 1)
        val switched = mergeLiveTurnStatus(current, nextTurn)!!
        assertEquals("s1:4:2000", switched.turnId)
        assertEquals("", switched.text)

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

        val t1Dup = reduceToolUseEvent(
            existing = t1,
            p = jsonObj("""{"botId":"b1","turnId":"t1","seq":1,"tool":"bash","toolCount":1,"createdAt":1050}"""),
            nowMs = 1060L,
        )
        assertEquals(1, t1Dup.steps?.size)

        val t2 = reduceToolUseEvent(
            existing = t1Dup,
            p = jsonObj("""{"botId":"b1","turnId":"t1","seq":2,"tool":"bash","toolCount":2,"createdAt":1100}"""),
            nowMs = 1100L,
        )
        assertEquals(2, t2.steps?.size)
        assertEquals(2, t2.toolCount)
        assertEquals(listOf("bash", "bash"), t2.steps?.map { it.tool })

        val withChunk = reduceTurnChunkEvent(
            existing = t2,
            p = jsonObj("""{"botId":"b1","turnId":"t1","chunk":"Running build\n","startedAt":1000}"""),
            nowMs = 1200L,
        )!!
        assertEquals("Running build\n", withChunk.text)
        assertEquals(2, withChunk.steps?.size)

        val zeroStartChunk = reduceTurnChunkEvent(
            existing = null,
            p = jsonObj("""{"botId":"b1","turnId":"t2","chunk":"Hello","startedAt":0}"""),
            nowMs = 1764720000000L,
        )!!
        assertEquals(1764720000000L, zeroStartChunk.startedAt)
        assertEquals("Hello", zeroStartChunk.text)

        // Thought-only turn_chunk and turn_plan reduce cleanly without requiring non-empty chunk text.
        val thought = reduceTurnChunkEvent(
            existing = null,
            p = jsonObj("""{"botId":"b1","turnId":"t3","chunk":"","segmentSeq":1,"interimKind":"thought","interimText":"Checking catalog."}"""),
            nowMs = 1764720001000L,
        )!!
        assertEquals(1L, thought.segmentSeq)
        assertEquals("thought", thought.interimKind)
        assertEquals("Checking catalog.", thought.interimText)

        val withPlan = reduceTurnPlanEvent(
            existing = thought,
            p = jsonObj("""{"botId":"b1","turnId":"t3","plan":{"done":2,"total":4,"current":"Register module"}}"""),
            nowMs = 1764720002000L,
        )!!
        assertEquals(2, withPlan.plan?.done)
        assertEquals(4, withPlan.plan?.total)
        assertEquals("Register module", withPlan.plan?.current)

        val nextSeg = reduceTurnChunkEvent(
            existing = withPlan,
            p = jsonObj("""{"botId":"b1","turnId":"t3","chunk":"Patching now.","segmentSeq":2,"interimKind":"prose","interimText":"Patching now.","segments":[{"seq":1,"kind":"thought","text":"Checking catalog.","createdAt":1764720001000}]}"""),
            nowMs = 1764720003000L,
        )!!
        assertEquals(2L, nextSeg.segmentSeq)
        assertEquals("prose", nextSeg.interimKind)
        assertEquals("Patching now.", nextSeg.interimText)
        assertEquals(1, nextSeg.segments?.size)

        // Semantic tool summary matches Web and Apple.
        assertEquals(ToolSummaryCategory.READ, classifyToolName("mcp__fs__read_file"))
        assertEquals(ToolSummaryCategory.RUN, classifyToolName("Bash"))
        assertEquals(
            listOf("read_file \u00d72", "ssh macbook ' echo ok ' \u00d72"),
            aggregateToolChips(
                listOf(
                    LiveTurnStep(1, "tool", "read_file", 1),
                    LiveTurnStep(2, "tool", "ssh macbook '\necho ok\n'", 2),
                    LiveTurnStep(3, "tool", "read_file", 3),
                    LiveTurnStep(4, "tool", "ssh macbook '  echo ok '", 4),
                )
            )
        )
        val fakeT: (String, Map<String, Any>) -> String = { k, vars ->
            when (k) {
                "toolSummaryRead" -> "read ${vars["count"]} files"
                "toolSummaryRunOne" -> "ran 1 command"
                "toolSummaryListSep" -> ", "
                else -> k
            }
        }
        assertEquals("Read 4 files, ran 1 command", formatToolSummary(listOf("read_file \u00d74", "bash"), fakeT))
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
        events = mergeTaskToolEvent(
            events,
            "tsk_1",
            jsonObj("""{"taskId":"tsk_1","botId":"b1","seq":5,"tool":"bash","createdAt":1700000002000}"""),
        )

        val liveSteps = buildLiveTaskSteps(events)
        assertEquals(listOf("bash", "bash"), liveSteps.map { it.tool })
        assertEquals(listOf(4L, 5L), liveSteps.map { it.seq })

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
    fun botTaskCanAcceptMessagesMatchesKindAndLifecycle() {
        assertTrue(BotTask(id = "t1", botId = "b1", kind = "worker", status = "running").canAcceptMessages)
        assertTrue(BotTask(id = "t2", botId = "b1", kind = "worker", status = "completed").canAcceptMessages)
        assertTrue(BotTask(id = "t3", botId = "b1", kind = "worker", status = "failed").canAcceptMessages)
        assertFalse(BotTask(id = "t4", botId = "b1", kind = "worker", status = "cancelled").canAcceptMessages)

        assertTrue(BotTask(id = "d1", botId = "b1", kind = "desktop", status = "running").canAcceptMessages)
        assertTrue(BotTask(id = "d2", botId = "b1", kind = "desktop", status = "queued").canAcceptMessages)
        assertTrue(BotTask(id = "d3", botId = "b1", kind = "desktop", status = "waiting_takeover").canAcceptMessages)
        assertFalse(BotTask(id = "d4", botId = "b1", kind = "desktop", status = "completed").canAcceptMessages)
        assertFalse(BotTask(id = "d5", botId = "b1", kind = "desktop", status = "failed").canAcceptMessages)
        assertFalse(BotTask(id = "d6", botId = "b1", kind = "desktop", status = "cancelled").canAcceptMessages)

        assertFalse(BotTask(id = "r1", botId = "b1", kind = "routine", status = "running").canAcceptMessages)
        assertFalse(BotTask(id = "r2", botId = "b1", kind = "routine", status = "completed").canAcceptMessages)
    }

    @Test
    fun insertImageTokensAtCursorAndFileDetectionWork() {
        val (t1, c1) = insertImageTokensAtCursor("", 0, 0, startIndex = 1, count = 1)
        assertEquals("[Image #1] ", t1)
        assertEquals(t1.length, c1)

        val (t2, c2) = insertImageTokensAtCursor("check error please", 5, 5, startIndex = 1, count = 1)
        assertEquals("check [Image #1] error please", t2)
        assertEquals("check [Image #1]".length, c2)

        val (t3, c3) = insertImageTokensAtCursor("see HERE now", 4, 8, startIndex = 2, count = 2)
        assertEquals("see [Image #2] [Image #3] now", t3)
        assertEquals("see [Image #2] [Image #3]".length, c3)

        assertEquals("see [Image #2] now", removeImageTokenFromDraft(t3, 2))

        assertTrue(isImageFileName("screenshot.PNG"))
        assertTrue(isImageFileName("photo.heic"))
        assertFalse(isImageFileName("report.pdf"))
        assertFalse(isImageFileName("README"))
    }

    @Test
    fun worklogPillOrdersAboveSameTurnAssistantAndStage() {
        val msgs = listOf(
            ChatMessage(id = "u1", role = "user", sessionId = "s1", turn = 1),
            ChatMessage(id = "a1", role = "assistant", sessionId = "s1", turn = 1),
            ChatMessage(id = "st1", role = "stage", sessionId = "s1", turn = 1),
            ChatMessage(id = "r1", role = "agent_reply", sessionId = "s1", turn = 1),
            ChatMessage(id = "u2", role = "user", sessionId = "s1", turn = 2),
            ChatMessage(id = "r2", role = "agent_reply", sessionId = "s1", turn = 2),
            ChatMessage(id = "a2", role = "assistant", sessionId = "s1", turn = 2),
        )
        assertEquals(
            listOf("u1", "r1", "a1", "st1", "u2", "r2", "a2"),
            orderMessagesForDisplay(msgs).map { it.id },
        )

        val entries = listOf(
            TimelineEntry.Message(ChatMessage(id = "u3", role = "user", sessionId = "s1", turn = 3)),
            TimelineEntry.Message(ChatMessage(id = "a3", role = "assistant", sessionId = "s1", turn = 3)),
            TimelineEntry.Message(ChatMessage(id = "st3", role = "stage", sessionId = "s1", turn = 3)),
        )
        assertEquals(1, findLiveTurnInsertIndex(entries, "s1", 3))
        assertEquals(3, findLiveTurnInsertIndex(entries, "s1", 4))
    }

    @Test
    fun reconcileLiveTurnsClearsCompactingAndMissingLiveTurns() {
        val liveTurns = mutableMapOf(
            "idleBot" to LiveTurn(turnId = "t-idle", text = "old"),
            "compactingBot" to LiveTurn(turnId = "t-compact", text = "old"),
            "staleLiveBot" to LiveTurn(turnId = "t-stale", text = "old"),
            "removedBot" to LiveTurn(turnId = "t-removed", text = "old"),
            "activeBot" to LiveTurn(turnId = "s1:2:100", startedAt = 100L, text = "hello"),
        )
        val tools = mutableMapOf(
            "idleBot" to "read",
            "compactingBot" to "bash",
            "staleLiveBot" to "write",
            "removedBot" to "grep",
        )
        val statuses = listOf(
            BotStatus(id = "idleBot", busy = false, compacting = false),
            BotStatus(
                id = "compactingBot",
                busy = true,
                compacting = true,
                liveTurn = LiveTurn(turnId = "t-compact", startedAt = 200L, text = "should clear"),
            ),
            BotStatus(id = "staleLiveBot", busy = true, compacting = false, liveTurn = null),
            BotStatus(
                id = "activeBot",
                busy = true,
                compacting = false,
                liveTurn = LiveTurn(turnId = "s1:2:100", startedAt = 100L, lastTool = "edit", text = "hello world"),
            ),
        )

        reconcileLiveTurnsFromBots(liveTurns, tools, statuses)

        assertFalse("idleBot" in liveTurns)
        assertFalse("idleBot" in tools)
        assertFalse("compactingBot" in liveTurns)
        assertFalse("compactingBot" in tools)
        assertFalse("staleLiveBot" in liveTurns)
        assertEquals("write", tools["staleLiveBot"])
        assertFalse("removedBot" in liveTurns)
        assertFalse("removedBot" in tools)
        assertEquals("hello world", liveTurns["activeBot"]?.text)
        assertEquals("edit", tools["activeBot"])
    }
}
