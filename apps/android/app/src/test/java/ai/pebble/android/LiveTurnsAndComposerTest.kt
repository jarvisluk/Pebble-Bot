package ai.pebble.android
import ai.pebble.android.data.BotTask; import ai.pebble.android.data.BotStatus; import ai.pebble.android.data.BotTaskEvent; import ai.pebble.android.data.ChatMessage; import ai.pebble.android.data.HubJson; import ai.pebble.android.data.LiveTimelineItem; import ai.pebble.android.data.LiveTurn; import ai.pebble.android.data.LiveTurnSegment; import ai.pebble.android.data.LiveTurnStep; import ai.pebble.android.data.PendingApproval; import ai.pebble.android.data.PendingQuestion; import ai.pebble.android.data.PendingSecretRequest; import ai.pebble.android.data.QueuedItem; import ai.pebble.android.data.ToolSummaryCategory; import ai.pebble.android.data.aggregateToolChips; import ai.pebble.android.data.buildLiveTurnTimeline; import ai.pebble.android.data.isNoReplyMarker; import ai.pebble.android.data.isStaleLiveTurnEvent; import ai.pebble.android.data.parseTurnSteerEpoch; import ai.pebble.android.data.reduceTurnSteeredEvent; import ai.pebble.android.data.visibleLiveTimelineItems; import ai.pebble.android.data.classifyToolName; import ai.pebble.android.data.coalesceChunkBatch; import ai.pebble.android.data.formatToolSummary; import ai.pebble.android.data.mergeLiveTurnStatus; import ai.pebble.android.data.mergeTaskToolEvent; import ai.pebble.android.data.reconcileLiveTurnsFromBots; import ai.pebble.android.data.reduceToolUseEvent; import ai.pebble.android.data.reduceTurnChunkEvent; import ai.pebble.android.data.reduceTurnPlanEvent; import ai.pebble.android.ui.chat.TimelineEntry; import ai.pebble.android.ui.chat.buildTimelineEntries; import ai.pebble.android.ui.chat.effectiveUserQueuedCount; import ai.pebble.android.ui.chat.findLiveTurnInsertIndex; import ai.pebble.android.ui.chat.findTimelineOverlayInsertIndex; import ai.pebble.android.ui.chat.groupTimelineOverlays; import ai.pebble.android.ui.chat.insertImageTokensAtCursor; import ai.pebble.android.ui.chat.isImageFileName; import ai.pebble.android.ui.chat.isLiveTurnAlreadyPersisted; import ai.pebble.android.ui.chat.orderMessagesForDisplay; import ai.pebble.android.ui.chat.removeImageTokenFromDraft; import ai.pebble.android.ui.chat.shouldDisplayAgentReply; import ai.pebble.android.ui.chat.visibleUserQueuedItems; import ai.pebble.android.ui.desktop.buildLiveTaskSteps; import kotlinx.serialization.json.JsonObject; import kotlinx.serialization.json.JsonPrimitive; import kotlinx.serialization.json.jsonObject; import org.junit.Assert.assertEquals; import org.junit.Assert.assertFalse; import org.junit.Assert.assertNull; import org.junit.Assert.assertTrue; import org.junit.Test
class LiveTurnsAndComposerTest {
    private fun jsonObj(raw: String): JsonObject = HubJson.parseToJsonElement(raw).jsonObject
    @Test fun mergeLiveTurnStatusIsMonotonicAndNeverRegressesNewerSseState() {
        val current = LiveTurn(turnId = "s1:3:1000", sessionId = "s1", turn = 3, startedAt = 1000L, steps = listOf( LiveTurnStep(seq = 1L, kind = "tool", tool = "read_file", createdAt = 1100L), LiveTurnStep(seq = 2L, kind = "tool", tool = "bash", createdAt = 1200L) ), toolCount = 2, lastTool = "bash", text = "Inspecting files and running tests..."); val stale = LiveTurn(turnId = "s1:3:1000", sessionId = "s1", turn = 3, startedAt = 1000L, steps = listOf(LiveTurnStep(seq = 1L, kind = "tool", tool = "read_file", createdAt = 1100L)), toolCount = 1, lastTool = "read_file", text = "Inspecting"); val mergedStale = mergeLiveTurnStatus(current, stale)!!; assertEquals(2, mergedStale.steps?.size); assertEquals(2, mergedStale.toolCount); assertEquals("bash", mergedStale.lastTool); assertEquals("Inspecting files and running tests...", mergedStale.text)
        val newer = stale.copy(steps = listOf( LiveTurnStep(seq = 1L, kind = "tool", tool = "read_file", createdAt = 1100L), LiveTurnStep(seq = 2L, kind = "tool", tool = "bash", createdAt = 1200L), LiveTurnStep(seq = 3L, kind = "tool", tool = "bash", createdAt = 1300L) ), toolCount = 3, lastTool = "bash", text = "Inspecting files and running tests... all green!"); val mergedNewer = mergeLiveTurnStatus(current, newer)!!; assertEquals(3, mergedNewer.steps?.size); assertEquals(3, mergedNewer.toolCount); assertEquals("Inspecting files and running tests... all green!", mergedNewer.text); val nextTurn = LiveTurn(turnId = "s1:4:2000", startedAt = 2000L, lastTool = "grep", toolCount = 1); val switched = mergeLiveTurnStatus(current, nextTurn)!!; assertEquals("s1:4:2000", switched.turnId); assertEquals("", switched.text); assertNull(mergeLiveTurnStatus(current, null))
    }
    @Test fun reduceToolUseAndTurnChunkPreserveDuplicateConsecutiveToolsAndDedupBySeq() {
        val t1 = reduceToolUseEvent(
            existing = null,
            p = jsonObj("""{"botId":"b1","turnId":"t1","sessionId":"s1","turn":1,"seq":1,"tool":"bash","toolCount":1,"startedAt":1000,"createdAt":1050}"""),
            nowMs = 1050L,
        )
        assertEquals(1, t1.steps?.size); assertEquals("bash", t1.lastTool)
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
        assertEquals(2, t2.steps?.size); assertEquals(2, t2.toolCount); assertEquals(listOf("bash", "bash"), t2.steps?.map { it.tool })
        val withChunk = reduceTurnChunkEvent(
            existing = t2,
            p = jsonObj("""{"botId":"b1","turnId":"t1","chunk":"Running build\n","startedAt":1000}"""),
            nowMs = 1200L,
        )!!
        assertEquals("Running build\n", withChunk.text); assertEquals(2, withChunk.steps?.size)
        val zeroStartChunk = reduceTurnChunkEvent(
            existing = null,
            p = jsonObj("""{"botId":"b1","turnId":"t2","chunk":"Hello","startedAt":0}"""),
            nowMs = 1764720000000L,
        )!!
        assertEquals(1764720000000L, zeroStartChunk.startedAt); assertEquals("Hello", zeroStartChunk.text)
        val thought = reduceTurnChunkEvent(
            existing = null,
            p = jsonObj("""{"botId":"b1","turnId":"t3","chunk":"","segmentSeq":1,"interimKind":"thought","interimText":"Checking catalog."}"""),
            nowMs = 1764720001000L,
        )!!
        assertEquals(1L, thought.segmentSeq); assertEquals("thought", thought.interimKind); assertEquals("Checking catalog.", thought.interimText)
        val withPlan = reduceTurnPlanEvent(
            existing = thought,
            p = jsonObj("""{"botId":"b1","turnId":"t3","plan":{"done":2,"total":4,"current":"Register module"}}"""),
            nowMs = 1764720002000L,
        )!!
        assertEquals(2, withPlan.plan?.done); assertEquals(4, withPlan.plan?.total); assertEquals("Register module", withPlan.plan?.current)
        val nextSeg = reduceTurnChunkEvent(
            existing = withPlan,
            p = jsonObj("""{"botId":"b1","turnId":"t3","chunk":"Patching now.","segmentSeq":2,"interimKind":"prose","interimText":"Patching now.","segments":[{"seq":1,"kind":"thought","text":"Checking catalog.","createdAt":1764720001000}]}"""),
            nowMs = 1764720003000L,
        )!!
        assertEquals(2L, nextSeg.segmentSeq); assertEquals("prose", nextSeg.interimKind); assertEquals("Patching now.", nextSeg.interimText); assertEquals(1, nextSeg.segments?.size); assertEquals(ToolSummaryCategory.READ, classifyToolName("mcp__fs__read_file")); assertEquals(ToolSummaryCategory.RUN, classifyToolName("Bash")); assertEquals(listOf("read_file \u00d72", "ssh macbook ' echo ok ' \u00d72"), aggregateToolChips( listOf( LiveTurnStep(1, "tool", "read_file", 1), LiveTurnStep(2, "tool", "ssh macbook '\necho ok\n'", 2), LiveTurnStep(3, "tool", "read_file", 3), LiveTurnStep(4, "tool", "ssh macbook '  echo ok '", 4) ) ))
        val fakeT: (String, Map<String, Any>) -> String = { k, vars ->
            when (k) {
                "toolSummaryRead" -> "read ${vars["count"]} files"; "toolSummaryRunOne" -> "ran 1 command"
                "toolSummaryListSep" -> ", "
                else -> k
            }
        }
        assertEquals("Read 4 files, ran 1 command", formatToolSummary(listOf("read_file \u00d74", "bash"), fakeT))
    }
    @Test fun mergeTaskToolEventAndBuildLiveTaskStepsKeepConsecutiveSameToolAndScopeToCurrentTurn() {
        var events = listOf(BotTaskEvent(seq = 1L, taskId = "tsk_1", botId = "b1", eventType = "tool_use", payload = JsonObject(mapOf("tool" to JsonPrimitive("read_file")))), BotTaskEvent(seq = 2L, taskId = "tsk_1", botId = "b1", eventType = "message", payload = JsonObject(mapOf("role" to JsonPrimitive("assistant"), "text" to JsonPrimitive("Turn 1 done")))), BotTaskEvent(seq = 3L, taskId = "tsk_1", botId = "b1", eventType = "message", payload = JsonObject(mapOf("role" to JsonPrimitive("user"), "text" to JsonPrimitive("Follow up")))))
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
        val liveSteps = buildLiveTaskSteps(events); assertEquals(listOf("bash", "bash"), liveSteps.map { it.tool }); assertEquals(listOf(4L, 5L), liveSteps.map { it.seq })
        val taskWithLive = HubJson.decodeFromString<BotTask>(
            """{"id":"tsk_1","botId":"b1","kind":"worker","status":"running","liveText":"Streaming output"}""",
        )
        assertEquals("Streaming output", taskWithLive.liveText)
        val taskWithoutLive = HubJson.decodeFromString<BotTask>(
            """{"id":"tsk_2","botId":"b1","kind":"worker","status":"waiting"}""",
        )
        assertNull(taskWithoutLive.liveText)
    }
    @Test fun botTaskCanAcceptMessagesMatchesKindAndLifecycle() {
        assertTrue(BotTask(id = "t1", botId = "b1", kind = "worker", status = "running").canAcceptMessages); assertTrue(BotTask(id = "t2", botId = "b1", kind = "worker", status = "completed").canAcceptMessages); assertTrue(BotTask(id = "t3", botId = "b1", kind = "worker", status = "failed").canAcceptMessages); assertFalse(BotTask(id = "t4", botId = "b1", kind = "worker", status = "cancelled").canAcceptMessages); assertTrue(BotTask(id = "d1", botId = "b1", kind = "desktop", status = "running").canAcceptMessages); assertTrue(BotTask(id = "d2", botId = "b1", kind = "desktop", status = "queued").canAcceptMessages); assertTrue(BotTask(id = "d3", botId = "b1", kind = "desktop", status = "waiting_takeover").canAcceptMessages); assertFalse(BotTask(id = "d4", botId = "b1", kind = "desktop", status = "completed").canAcceptMessages); assertFalse(BotTask(id = "d5", botId = "b1", kind = "desktop", status = "failed").canAcceptMessages); assertFalse(BotTask(id = "d6", botId = "b1", kind = "desktop", status = "cancelled").canAcceptMessages); assertFalse(BotTask(id = "r1", botId = "b1", kind = "routine", status = "running").canAcceptMessages); assertFalse(BotTask(id = "r2", botId = "b1", kind = "routine", status = "completed").canAcceptMessages)
    }
    @Test fun insertImageTokensAtCursorAndFileDetectionWork() { val (t1, c1) = insertImageTokensAtCursor("", 0, 0, startIndex = 1, count = 1); assertEquals("[Image #1] ", t1); assertEquals(t1.length, c1); val (t2, c2) = insertImageTokensAtCursor("check error please", 5, 5, startIndex = 1, count = 1); assertEquals("check [Image #1] error please", t2); assertEquals("check [Image #1]".length, c2); val (t3, c3) = insertImageTokensAtCursor("see HERE now", 4, 8, startIndex = 2, count = 2); assertEquals("see [Image #2] [Image #3] now", t3); assertEquals("see [Image #2] [Image #3]".length, c3); assertEquals("see [Image #2] now", removeImageTokenFromDraft(t3, 2)); assertTrue(isImageFileName("screenshot.PNG")); assertTrue(isImageFileName("photo.heic")); assertFalse(isImageFileName("report.pdf")); assertFalse(isImageFileName("README")) }
    @Test fun worklogPillOrdersAboveSameTurnAssistantWithoutCrossingStageOrCard() { val msgs = listOf(ChatMessage(id = "u1", role = "user", sessionId = "s1", turn = 1), ChatMessage(id = "a1", role = "assistant", sessionId = "s1", turn = 1), ChatMessage(id = "st1", role = "stage", sessionId = "s1", turn = 1), ChatMessage(id = "r1", role = "agent_reply", sessionId = "s1", turn = 1), ChatMessage(id = "u2", role = "user", sessionId = "s1", turn = 2), ChatMessage(id = "r2", role = "agent_reply", sessionId = "s1", turn = 2), ChatMessage(id = "a2", role = "assistant", sessionId = "s1", turn = 2)); assertEquals(listOf("u1", "a1", "st1", "r1", "u2", "r2", "a2"), orderMessagesForDisplay(msgs).map { it.id }); val cardMsgs = listOf(ChatMessage(id = "u1", role = "user", sessionId = "s1", turn = 1), ChatMessage(id = "c1", role = "card", sessionId = "s1", turn = 1), ChatMessage(id = "r1", role = "agent_reply", sessionId = "s1", turn = 1)); assertEquals(listOf("u1", "c1", "r1"), orderMessagesForDisplay(cardMsgs).map { it.id }); val entries = listOf(TimelineEntry.Message(ChatMessage(id = "u3", role = "user", sessionId = "s1", turn = 3)), TimelineEntry.Message(ChatMessage(id = "a3", role = "assistant", sessionId = "s1", turn = 3)), TimelineEntry.Message(ChatMessage(id = "st3", role = "stage", sessionId = "s1", turn = 3))); assertEquals(1, findLiveTurnInsertIndex(entries, "s1", 3)); assertEquals(3, findLiveTurnInsertIndex(entries, "s1", 4)); assertEquals(3, findLiveTurnInsertIndex(entries, "s1", 3, afterMessageId = "st3")) }
    @Test fun reconcileLiveTurnsClearsCompactingAndMissingLiveTurns() {
        val liveTurns = mutableMapOf("idleBot" to LiveTurn(turnId = "t-idle", text = "old"), "compactingBot" to LiveTurn(turnId = "t-compact", text = "old"), "staleLiveBot" to LiveTurn(turnId = "t-stale", text = "old"), "removedBot" to LiveTurn(turnId = "t-removed", text = "old"), "activeBot" to LiveTurn(turnId = "s1:2:100", startedAt = 100L, toolCount = 1, lastTool = "read_file", text = "hello")); val tools = mutableMapOf("idleBot" to "read", "compactingBot" to "bash", "staleLiveBot" to "write", "removedBot" to "grep", "activeBot" to "read_file"); val statuses = listOf(BotStatus(id = "idleBot", busy = false, compacting = false), BotStatus(id = "compactingBot", busy = true, compacting = true, liveTurn = LiveTurn(turnId = "t-compact", startedAt = 200L, text = "should clear")), BotStatus(id = "staleLiveBot", busy = true, compacting = false, liveTurn = null), BotStatus( id = "activeBot", busy = true, compacting = false, liveTurn = LiveTurn(turnId = "s1:2:100", startedAt = 100L, toolCount = 2, lastTool = "edit", text = "hello world") )); reconcileLiveTurnsFromBots(liveTurns, tools, statuses); assertFalse("idleBot" in liveTurns); assertFalse("idleBot" in tools); assertFalse("compactingBot" in liveTurns); assertFalse("compactingBot" in tools); assertFalse("staleLiveBot" in liveTurns); assertEquals("write", tools["staleLiveBot"]); assertFalse("removedBot" in liveTurns); assertFalse("removedBot" in tools); assertEquals("hello world", liveTurns["activeBot"]?.text); assertEquals("edit", tools["activeBot"])
        reconcileLiveTurnsFromBots(liveTurns, tools, listOf(BotStatus(id = "activeBot", busy = true, compacting = false, liveTurn = LiveTurn(turnId = "s1:2:200:s1", sessionId = "s1", turn = 2, startedAt = 200L))))
        assertEquals("s1:2:200:s1", liveTurns["activeBot"]?.turnId); assertFalse("activeBot" in tools)
    }
    @Test fun orderMessagesForDisplayKeepsSteeredBoundaryBetweenPreAndPostAgentReplies() {
        val msgs = listOf(
            ChatMessage(id = "u1", role = "user", sessionId = "s1", turn = 5),
            ChatMessage(id = "r_pre", role = "agent_reply", sessionId = "s1", turn = 5),
            ChatMessage(id = "u2", role = "user", sessionId = "s1", turn = 5, steered = true),
            ChatMessage(id = "a_post", role = "assistant", sessionId = "s1", turn = 5),
            ChatMessage(id = "uq", role = "user", sessionId = "s1", turn = 6),
            ChatMessage(id = "r_post", role = "agent_reply", sessionId = "s1", turn = 5),
        )
        assertEquals(listOf("u1", "r_pre", "u2", "r_post", "a_post", "uq"), orderMessagesForDisplay(msgs).map { it.id })
    }
    @Test fun orderAndInterimOrderArePreservedAcrossReducersStatusSyncAndCoalescing() {
        val batch = coalesceChunkBatch(
            listOf(
                "turn_chunk" to jsonObj("""{"botId":"b1","turnId":"t1","segmentSeq":1,"interimKind":"prose","interimText":"Hello","interimOrder":4,"chunk":"Hello"}"""),
                "turn_chunk" to jsonObj("""{"botId":"b1","turnId":"t1","segmentSeq":1,"interimKind":"prose","chunk":" world"}"""),
            ),
        )
        assertEquals(1, batch.size)
        val coalesced = reduceTurnChunkEvent(null, batch[0].second, nowMs = 1000L)!!
        assertEquals(4L, coalesced.interimOrder)
        assertEquals("Hello world", coalesced.interimText)

        val withTool = reduceToolUseEvent(
            existing = coalesced,
            p = jsonObj("""{"botId":"b1","turnId":"t1","seq":1,"order":5,"tool":"read_file","toolCount":1,"createdAt":1100,"segmentSeq":1,"interimOrder":4,"segments":[{"seq":1,"kind":"prose","text":"Hello world","createdAt":1000,"order":4}]}"""),
            nowMs = 1100L,
        )
        assertEquals(5L, withTool.steps?.first()?.order)
        assertEquals(4L, withTool.segments?.first()?.order)
        assertEquals(4L, withTool.interimOrder)

        val synced = mergeLiveTurnStatus(
            existing = withTool,
            incoming = LiveTurn(
                turnId = "t1",
                startedAt = 1000L,
                steps = listOf(LiveTurnStep(seq = 1L, kind = "tool", tool = "read_file", createdAt = 1100L, order = 0L)),
                segments = listOf(LiveTurnSegment(seq = 1L, kind = "prose", text = "Hello world", createdAt = 1000L, order = 0L)),
                segmentSeq = 1L,
                interimKind = "prose",
                interimText = "Hello world",
                interimOrder = 0L,
            ),
        )!!
        assertEquals(5L, synced.steps?.first()?.order)
        assertEquals(4L, synced.segments?.first()?.order)
        assertEquals(4L, synced.interimOrder)
    }
    @Test fun buildLiveTurnTimelineOrdersByOrderAndGroupsAdjacentToolBursts() {
        val turn = LiveTurn(
            turnId = "t1",
            startedAt = 1000L,
            segments = listOf(
                LiveTurnSegment(seq = 1L, kind = "thought", text = "Checking repository layout.", createdAt = 1010L, order = 1L),
                LiveTurnSegment(seq = 2L, kind = "prose", text = "Found the target file.", createdAt = 1050L, order = 5L),
            ),
            steps = listOf(
                LiveTurnStep(seq = 1L, kind = "tool", tool = "read_file", createdAt = 1020L, order = 2L),
                LiveTurnStep(seq = 2L, kind = "tool", tool = "read_file", createdAt = 1030L, order = 3L),
                LiveTurnStep(seq = 3L, kind = "tool", tool = "grep", createdAt = 1040L, order = 4L),
                LiveTurnStep(seq = 4L, kind = "tool", tool = "edit_file", createdAt = 1060L, order = 6L),
            ),
            segmentSeq = 3L,
            interimKind = "prose",
            interimText = "Applying the fix now.",
            interimOrder = 7L,
        )
        val items = buildLiveTurnTimeline(turn)
        assertEquals(5, items.size)
        val seg1 = items[0] as LiveTimelineItem.Segment
        assertEquals("thought", seg1.kind)
        assertEquals("Checking repository layout.", seg1.text)
        assertFalse(seg1.isActive)

        val burst1 = items[1] as LiveTimelineItem.ToolBurst
        assertEquals(listOf("read_file \u00d72", "grep"), burst1.chips)

        val seg2 = items[2] as LiveTimelineItem.Segment
        assertEquals("prose", seg2.kind)
        assertEquals("Found the target file.", seg2.text)

        val burst2 = items[3] as LiveTimelineItem.ToolBurst
        assertEquals(listOf("edit_file"), burst2.chips)

        val active = items[4] as LiveTimelineItem.Segment
        assertEquals("prose", active.kind)
        assertEquals("Applying the fix now.", active.text)
        assertTrue(active.isActive)
    }
    @Test fun buildLiveTurnTimelineFallsBackToCreatedAtAndSeqForLegacyPayloads() {
        val legacy = LiveTurn(
            turnId = "t-legacy",
            startedAt = 1000L,
            segments = listOf(
                LiveTurnSegment(seq = 1L, kind = "thought", text = "Planning", createdAt = 1010L, order = 0L),
            ),
            steps = listOf(
                LiveTurnStep(seq = 1L, kind = "tool", tool = "bash", createdAt = 1020L, order = 0L),
                LiveTurnStep(seq = 2L, kind = "tool", tool = "bash", createdAt = 1025L, order = 0L),
            ),
            segmentSeq = 2L,
            interimKind = "prose",
            interimText = "Streaming response",
            interimOrder = 0L,
        )
        val items = buildLiveTurnTimeline(legacy)
        assertEquals(3, items.size)
        assertEquals("thought", (items[0] as LiveTimelineItem.Segment).kind)
        assertEquals(listOf("bash \u00d72"), (items[1] as LiveTimelineItem.ToolBurst).chips)
        assertEquals("Streaming response", (items[2] as LiveTimelineItem.Segment).text)
        assertTrue((items[2] as LiveTimelineItem.Segment).isActive)

        val subBotFallback = LiveTurn(
            turnId = "task_1",
            startedAt = 2000L,
            steps = listOf(LiveTurnStep(seq = 1L, kind = "tool", tool = "read_file", createdAt = 2010L)),
            text = "Sub-bot live text",
        )
        val subItems = buildLiveTurnTimeline(subBotFallback)
        assertEquals(2, subItems.size)
        assertEquals(listOf("read_file"), (subItems[0] as LiveTimelineItem.ToolBurst).chips)
        assertEquals("Sub-bot live text", (subItems[1] as LiveTimelineItem.Segment).text)
    }
    @Test fun isLiveTurnAlreadyPersistedPreventsDoubleBubbleOnHandoff() {
        val live = LiveTurn(turnId = "s1:3:1000", sessionId = "s1", turn = 3, interimKind = "prose", interimText = "Final reply text.")
        val before = listOf(TimelineEntry.Message(ChatMessage(id = "u3", role = "user", sessionId = "s1", turn = 3, text = "Hi")))
        assertFalse(isLiveTurnAlreadyPersisted(live, before))
        val after = before + TimelineEntry.Message(ChatMessage(id = "a3", role = "assistant", sessionId = "s1", turn = 3, text = "Final reply text."))
        assertTrue(isLiveTurnAlreadyPersisted(live, after))
        val differentTurn = before + TimelineEntry.Message(ChatMessage(id = "a2", role = "assistant", sessionId = "s1", turn = 2, text = "Final reply text."))
        assertFalse(isLiveTurnAlreadyPersisted(live, differentTurn))
    }
    @Test fun visibleLiveTimelineItemsFoldsHistoricalProcessWhenCollapsed() {
        val items = listOf(
            LiveTimelineItem.Segment(id = "t1", seq = 1L, kind = "thought", text = "Thought 1", createdAt = 1000L, order = 1L, isActive = false),
            LiveTimelineItem.ToolBurst(id = "b1", steps = listOf(LiveTurnStep(seq = 1L, kind = "tool", tool = "read_file", createdAt = 1010L, order = 2L)), chips = listOf("read_file"), createdAt = 1010L, order = 2L),
            LiveTimelineItem.Segment(id = "p1", seq = 2L, kind = "prose", text = "Update", createdAt = 1020L, order = 3L, isActive = false),
            LiveTimelineItem.ToolBurst(id = "b2", steps = listOf(LiveTurnStep(seq = 2L, kind = "tool", tool = "bash", createdAt = 1030L, order = 4L)), chips = listOf("bash"), createdAt = 1030L, order = 4L),
        )
        assertEquals(listOf("p1", "b2"), visibleLiveTimelineItems(items, expanded = false).map { it.id })
        assertEquals(listOf("t1", "b1", "p1", "b2"), visibleLiveTimelineItems(items, expanded = true).map { it.id })
        assertEquals(listOf("p1"), visibleLiveTimelineItems(items.dropLast(1), expanded = false).map { it.id })
        val thoughtAndTool = listOf(
            LiveTimelineItem.Segment(id = "t1", seq = 1L, kind = "thought", text = "Old thought", createdAt = 1000L, order = 1L, isActive = false),
            LiveTimelineItem.ToolBurst(id = "b1", steps = listOf(LiveTurnStep(seq = 1L, kind = "tool", tool = "read_file", createdAt = 1010L, order = 2L)), chips = listOf("read_file"), createdAt = 1010L, order = 2L),
            LiveTimelineItem.Segment(id = "t2", seq = 2L, kind = "thought", text = "Checking magpie config", createdAt = 1020L, order = 3L, isActive = false),
            LiveTimelineItem.ToolBurst(id = "b2", steps = listOf(LiveTurnStep(seq = 2L, kind = "tool", tool = "grep", createdAt = 1030L, order = 4L)), chips = listOf("grep"), createdAt = 1030L, order = 4L),
        )
        assertEquals(listOf("t2", "b2"), visibleLiveTimelineItems(thoughtAndTool, expanded = false).map { it.id })
    }
    @Test fun midTurnSteerShowsPreSteerToolHistoryBetweenUsersAndKeepsLiveTurnAtBottom() {
        val u1 = ChatMessage(id = "u1", role = "user", sessionId = "s1", turn = 5, text = "first", createdAt = "2026-12-12T10:00:00.000Z")
        val rPre = ChatMessage(id = "r_pre", role = "agent_reply", sessionId = "s1", turn = 5, text = "Inspecting cache metrics", tools = listOf("read_file", "shell"), createdAt = "2026-12-12T10:00:05.000Z")
        val u2 = ChatMessage(id = "u2", role = "user", sessionId = "s1", turn = 5, text = "switch approach", steered = true, createdAt = "2026-12-12T10:00:06.000Z")
        val mid = listOf(u1, rPre, u2)
        assertTrue(shouldDisplayAgentReply(mid, 1))
        val midEntries = buildTimelineEntries(mid, showContextStats = false)
        assertEquals(listOf("u1", "r_pre", "u2"), midEntries.map { (it as TimelineEntry.Message).msg.id })
        assertEquals(3, findLiveTurnInsertIndex(midEntries, "s1", 5, queuedCount = 0, liveStartedAtMs = 1_765_533_606_500L))

        val aFinal = ChatMessage(id = "a_final", role = "assistant", sessionId = "s1", turn = 5, text = "final reply", createdAt = "2026-12-12T10:00:15.000Z")
        val doneEntries = buildTimelineEntries(mid + aFinal, showContextStats = false)
        assertEquals(listOf("u1", "r_pre", "u2", "a_final"), doneEntries.map { (it as TimelineEntry.Message).msg.id })

        val rPre2 = ChatMessage(id = "r_pre2", role = "agent_reply", sessionId = "s1", turn = 5, tools = listOf("grep"), createdAt = "2026-12-12T10:00:10.000Z")
        val u3 = ChatMessage(id = "u3", role = "user", sessionId = "s1", turn = 5, text = "one more", steered = true, createdAt = "2026-12-12T10:00:11.000Z")
        val multiEntries = buildTimelineEntries(mid + listOf(rPre2, u3), showContextStats = false)
        assertEquals(listOf("u1", "r_pre", "u2", "r_pre2", "u3"), multiEntries.map { (it as TimelineEntry.Message).msg.id })
        assertEquals(5, findLiveTurnInsertIndex(multiEntries, "s1", 5, queuedCount = 0, liveStartedAtMs = 1_765_533_611_500L))

        val legacy = listOf(
            u1,
            ChatMessage(id = "r_legacy", role = "agent_reply", sessionId = "s1", turn = 5, text = "trace", tools = listOf("shell")),
            ChatMessage(id = "int_1", role = "internal", sessionId = "s1", turn = 5, text = "hidden", tools = listOf("shell")),
            aFinal,
        )
        assertEquals(listOf("u1", "a_final"), buildTimelineEntries(legacy, showContextStats = false).map { (it as TimelineEntry.Message).msg.id })
    }
    @Test fun formatToolChipLabelCompactsFilePathsAndKeepsSuffix() {
        assertEquals("pebble-setup/SKILL.md", ai.pebble.android.data.formatToolChipLabel("File .agents/skills/pebble-setup/SKILL.md"))
        assertEquals("pebble/desktop_task.json", ai.pebble.android.data.formatToolChipLabel("File ../../state/harnesses/agy/pebble-acp/mcp/pebble/desktop_task.json"))
        assertEquals("pebble/request_takeover.json", ai.pebble.android.data.formatToolChipLabel("File ../../state/harnesses/agy/pebble-acp/mcp/pebble/request_takeover.json"))
        assertEquals("src/App.tsx \u00d73", ai.pebble.android.data.formatToolChipLabel("File /Users/junrong/codespace/bot-hub/web/src/App.tsx \u00d73"))
        assertEquals("README.md", ai.pebble.android.data.formatToolChipLabel("File README.md"))
        assertEquals("read_file", ai.pebble.android.data.formatToolChipLabel("read_file"))
        assertEquals("grep_search \u00d74", ai.pebble.android.data.formatToolChipLabel("grep_search \u00d74"))
        assertEquals("grep -rn \"magpie\" \"\$HOME/config/app/\$\"", ai.pebble.android.data.formatToolChipLabel("grep -rn \"magpie\" \"\$HOME/config/app/\$\" | head -n 35"))
        assertEquals("cat /tmp/out.log", ai.pebble.android.data.formatToolChipLabel("cat /tmp/out.log >/dev/null; sleep 4 \$P guard"))
        assertEquals("python3 /Users/junrong/scratch/edge-adc-oauth.py \u00d72", ai.pebble.android.data.formatToolChipLabel("python3 /Users/junrong/scratch/edge-adc-oauth.py 2>&1 | tail -n 10 \u00d72"))
        assertEquals("ssh macbook 'echo a | b'", ai.pebble.android.data.formatToolChipLabel("ssh macbook 'echo a | b'"))
    }
    @Test fun findLiveTurnInsertIndexStopsAtBoundaryMessagesAtOrBeforeLiveStart() {
        val u1 = TimelineEntry.Message(ChatMessage(id = "u1", role = "user", sessionId = "s1", turn = 5, text = "go", createdAt = "2026-12-21T10:00:00.000Z"))
        val aMid = TimelineEntry.Message(ChatMessage(id = "a_mid", role = "assistant", sessionId = "s1", turn = 5, text = "progress", createdAt = "2026-12-21T10:00:05.000Z"))
        val stMid = TimelineEntry.Message(ChatMessage(id = "st_mid", role = "stage", sessionId = "s1", turn = 5, text = "Worker task", createdAt = "2026-12-21T10:00:08.000Z"))
        val afterSendMs = java.time.Instant.parse("2026-12-21T10:00:05.050Z").toEpochMilli()
        val afterTaskMs = java.time.Instant.parse("2026-12-21T10:00:08.000Z").toEpochMilli()
        val beforeSendMs = java.time.Instant.parse("2026-12-21T10:00:01.000Z").toEpochMilli()

        assertEquals(2, findLiveTurnInsertIndex(listOf(u1, aMid), "s1", 5, queuedCount = 0, liveStartedAtMs = afterSendMs))
        assertEquals(3, findLiveTurnInsertIndex(listOf(u1, aMid, stMid), "s1", 5, queuedCount = 0, liveStartedAtMs = afterTaskMs))
        assertEquals(1, findLiveTurnInsertIndex(listOf(u1, aMid), "s1", 5, queuedCount = 0, liveStartedAtMs = beforeSendMs))
    }
    @Test fun buildLiveTurnTimelineSplitsAlternatingToolBurstsAndSegments() {
        val live = LiveTurn(
            turnId = "s1:5:1000",
            sessionId = "s1",
            turn = 5,
            startedAt = 1000L,
            steps = listOf(
                LiveTurnStep(seq = 1L, kind = "tool", tool = "read_file", createdAt = 1001L, order = 1L),
                LiveTurnStep(seq = 2L, kind = "tool", tool = "grep", createdAt = 1002L, order = 2L),
                LiveTurnStep(seq = 3L, kind = "tool", tool = "edit_file", createdAt = 1004L, order = 4L),
                LiveTurnStep(seq = 4L, kind = "tool", tool = "bash", createdAt = 1006L, order = 6L),
            ),
            segments = listOf(
                LiveTurnSegment(seq = 1L, kind = "prose", text = "first message", createdAt = 1003L, order = 3L),
                LiveTurnSegment(seq = 2L, kind = "thought", text = "planning patch", createdAt = 1005L, order = 5L),
            ),
            segmentSeq = 3L,
            interimKind = "prose",
            interimText = "done",
            interimOrder = 7L,
        )
        val items = buildLiveTurnTimeline(live)
        assertEquals(6, items.size)
        assertTrue(items[0] is LiveTimelineItem.ToolBurst)
        assertEquals("prose", (items[1] as LiveTimelineItem.Segment).kind)
        assertTrue(items[2] is LiveTimelineItem.ToolBurst)
        assertEquals("thought", (items[3] as LiveTimelineItem.Segment).kind)
        assertTrue(items[4] is LiveTimelineItem.ToolBurst)
        assertEquals("prose", (items[5] as LiveTimelineItem.Segment).kind)
        assertEquals(listOf("read_file", "grep"), (items[0] as LiveTimelineItem.ToolBurst).chips)
        assertEquals(listOf("edit_file"), (items[2] as LiveTimelineItem.ToolBurst).chips)
        assertEquals(listOf("bash"), (items[4] as LiveTimelineItem.ToolBurst).chips)
    }
    @Test fun buildLiveTurnTimelineSuppressesNoReplySentinel() {
        assertTrue(isNoReplyMarker("NO_REPLY"))
        assertTrue(isNoReplyMarker("  `no_reply`. "))
        assertFalse(isNoReplyMarker("NO_REPLY is a sentinel"))
        assertFalse(isNoReplyMarker("No problem"))

        val live = LiveTurn(
            turnId = "t-nr",
            startedAt = 1000L,
            steps = listOf(LiveTurnStep(seq = 1L, kind = "tool", tool = "MCP Tool call_tool", createdAt = 1001L, order = 1L)),
            segments = listOf(LiveTurnSegment(seq = 1L, kind = "prose", text = "NO_REPLY", createdAt = 1002L, order = 2L)),
            segmentSeq = 2L,
            interimKind = "prose",
            interimText = "`NO_REPLY`",
            interimOrder = 3L,
        )
        val items = buildLiveTurnTimeline(live)
        assertEquals(1, items.size)
        assertTrue(items[0] is LiveTimelineItem.ToolBurst)
    }
    @Test fun groupTimelineOverlaysAnchorsCardsChronologicallyAboveNewerMessages() {
        val entries = listOf(
            TimelineEntry.Message(ChatMessage(id = "u1", role = "user", sessionId = "s1", turn = 1, text = "first", createdAt = "2026-12-24T11:20:00Z")),
            TimelineEntry.Message(ChatMessage(id = "a1", role = "assistant", sessionId = "s1", turn = 1, text = "reply", createdAt = "2026-12-24T11:25:00Z")),
            TimelineEntry.Message(ChatMessage(id = "u2", role = "user", sessionId = "s1", turn = 2, text = "new question", createdAt = "2026-12-24T11:28:00Z")),
        )
        assertEquals(0, findTimelineOverlayInsertIndex(entries, "2026-12-24T11:19:00Z"))
        assertEquals(2, findTimelineOverlayInsertIndex(entries, "2026-12-24T11:26:00Z"))
        assertEquals(3, findTimelineOverlayInsertIndex(entries, "2026-12-24T11:29:00Z"))
        assertEquals(3, findTimelineOverlayInsertIndex(entries, null))

        val plan = groupTimelineOverlays(
            entries = entries,
            tasks = listOf(BotTask(id = "tsk_old", botId = "b1", kind = "worker", status = "running", createdAt = "2026-12-24T11:26:00Z")),
            approvals = listOf(PendingApproval(id = "apr_1", botId = "b1", toolName = "bash", createdAt = "2026-12-24T11:26:30Z")),
            questions = listOf(PendingQuestion(id = "q_1", botId = "b1", createdAt = "2026-12-24T11:29:00Z")),
            secrets = listOf(PendingSecretRequest(id = "sec_1", botId = "b1", label = "API Token", createdAt = "2026-12-24T11:19:00Z")),
        )
        assertEquals(listOf("sec_sec_1"), plan.byRowIndex[0]?.map { it.key })
        assertEquals(listOf("live_task_tsk_old", "apr_apr_1"), plan.byRowIndex[2]?.map { it.key })
        assertEquals(listOf("q_q_1"), plan.trailing.map { it.key })
    }
    @Test fun visibleUserQueuedItemsHidesSubtaskAndAutomatedCallbacks() {
        val items = listOf(
            QueuedItem(id = 1L, text = "User message", kind = "user", source = "android"),
            QueuedItem(id = 2L, text = "Full subtask reply...", kind = "bot", source = "bot_reply:tsk_1", fromBotId = "forge"),
            QueuedItem(id = 3L, text = "Task payload", kind = "task", source = "task:tsk_2"),
            QueuedItem(id = 4L, text = "Legacy bot reply", source = "bot_reply:tsk_3"),
            QueuedItem(id = 5L, text = "Ripple callback", source = "ripple:r1"),
            QueuedItem(id = 6L, text = "Routine run", source = "routine:rt1"),
            QueuedItem(id = 7L, text = "System notice", source = "system:notice"),
        )
        assertEquals(listOf(1L), visibleUserQueuedItems(items).map { it.id })
        assertEquals(1, effectiveUserQueuedCount(items, rawQueuedCount = 7))
        assertEquals(0, effectiveUserQueuedCount(items.drop(1), rawQueuedCount = 6))
        assertEquals(2, effectiveUserQueuedCount(emptyList(), rawQueuedCount = 2))
    }
    @Test fun findLiveTurnInsertIndexEnforcesHardAfterMessageIdBoundaryAndStableOverlaysAndTaskOrder() {
        val u1 = TimelineEntry.Message(ChatMessage(id = "u1", role = "user", sessionId = "s1", turn = 5, text = "go", createdAt = "2026-12-26T10:00:00.000Z"))
        val st1 = TimelineEntry.Message(ChatMessage(id = "st1", role = "stage", sessionId = "s1", turn = 5, text = "Worker 1", createdAt = "2026-12-26T10:00:05.000Z"))
        val st2 = TimelineEntry.Message(ChatMessage(id = "st2", role = "stage", sessionId = "s1", turn = 5, text = "Worker 2", createdAt = "2026-12-26T10:00:06.500Z"))
        val uq1 = TimelineEntry.Message(ChatMessage(id = "uq1", role = "user", sessionId = "s1", turn = 5, text = "follow-up", createdAt = "2026-12-26T10:00:09.000Z"))
        val skewedStartMs = java.time.Instant.parse("2026-12-26T10:00:01.000Z").toEpochMilli()

        assertEquals(3, findLiveTurnInsertIndex(listOf(u1, st1, st2), "s1", 5, queuedCount = 0, liveStartedAtMs = skewedStartMs, afterMessageId = "st2"))
        assertEquals(3, findLiveTurnInsertIndex(listOf(u1, st1, st2, uq1), "s1", 5, queuedCount = 1, liveStartedAtMs = skewedStartMs, afterMessageId = "st2"))

        // Reducer propagation of afterMessageId
        val fromStatus = mergeLiveTurnStatus(null, LiveTurn(turnId = "s1:5:1000:s1", sessionId = "s1", turn = 5, startedAt = 1000L, afterMessageId = "st1"))!!
        assertEquals("st1", fromStatus.afterMessageId)
        val afterTool = reduceToolUseEvent(fromStatus, jsonObj("""{"botId":"b1","turnId":"s1:5:1000:s1","seq":1,"tool":"grep","createdAt":1010}"""), nowMs = 1010L)
        assertEquals("st1", afterTool.afterMessageId)
        val nextChunk = reduceTurnChunkEvent(afterTool, jsonObj("""{"botId":"b1","turnId":"s1:5:2000:s2","sessionId":"s1","turn":5,"startedAt":2000,"afterMessageId":"st2","chunk":"next"}"""), nowMs = 2000L)!!
        assertEquals("st2", nextChunk.afterMessageId)

        // Stable secondary key sort on equal overlay timestamps
        val tiedPlan = groupTimelineOverlays(
            entries = listOf(u1, uq1),
            tasks = listOf(
                BotTask(id = "tsk_z", botId = "b1", kind = "worker", status = "running", createdAt = "2026-12-26T10:00:03.000Z"),
                BotTask(id = "tsk_a", botId = "b1", kind = "worker", status = "running", createdAt = "2026-12-26T10:00:03.000Z"),
            ),
            approvals = emptyList(),
            questions = emptyList(),
            secrets = emptyList(),
        )
        assertEquals(listOf("live_task_tsk_a", "live_task_tsk_z"), tiedPlan.byRowIndex[1]?.map { it.key })

        // upsertBotTaskOrdered maintains (createdAt DESC, id DESC)
        val tOld = BotTask(id = "tsk_1", botId = "b1", kind = "worker", status = "running", createdAt = "2026-12-26T10:00:01.000Z")
        val tNewA = BotTask(id = "tsk_a", botId = "b1", kind = "worker", status = "running", createdAt = "2026-12-26T10:00:05.000Z")
        val tNewB = BotTask(id = "tsk_b", botId = "b1", kind = "worker", status = "running", createdAt = "2026-12-26T10:00:05.000Z")
        var ordered = emptyList<BotTask>()
        ordered = ai.pebble.android.data.upsertBotTaskOrdered(ordered, tNewA)
        ordered = ai.pebble.android.data.upsertBotTaskOrdered(ordered, tOld)
        ordered = ai.pebble.android.data.upsertBotTaskOrdered(ordered, tNewB)
        assertEquals(listOf("tsk_b", "tsk_a", "tsk_1"), ordered.map { it.id })
    }
    @Test fun turnSteeredTransitionsAnchorAndRejectsStalePreSteerEpochs() {
        assertEquals(0, parseTurnSteerEpoch("s1:2:1000"))
        assertEquals(1, parseTurnSteerEpoch("s1:2:2000:s1"))
        assertEquals(12, parseTurnSteerEpoch("s1:2:3000:s12"))

        val initial = LiveTurn(turnId = "s1:2:1000", sessionId = "s1", turn = 2, startedAt = 1000L, afterMessageId = "u1", text = "Pre-steer")
        val steered = reduceTurnSteeredEvent(
            existing = initial,
            p = jsonObj("""{"botId":"b1","messageId":"u2","sessionId":"s1","turn":2,"turnId":"s1:2:2000:s1","afterMessageId":"u2","startedAt":2000}"""),
            nowMs = 2000L,
        )!!
        assertEquals("s1:2:2000:s1", steered.turnId)
        assertEquals("u2", steered.afterMessageId)
        assertTrue(isStaleLiveTurnEvent(steered, "s1:2:1000", "s1", 2))

        // Delayed pre-steer status/chunk/tool from epoch 0 must not jump back to u1.
        val afterStaleStatus = mergeLiveTurnStatus(steered, initial)!!
        assertEquals("s1:2:2000:s1", afterStaleStatus.turnId)
        assertEquals("u2", afterStaleStatus.afterMessageId)

        val afterStaleChunk = reduceTurnChunkEvent(steered, jsonObj("""{"botId":"b1","turnId":"s1:2:1000","sessionId":"s1","turn":2,"afterMessageId":"u1","chunk":"stale"}"""), nowMs = 2100L)!!
        assertEquals("s1:2:2000:s1", afterStaleChunk.turnId)
        assertEquals("u2", afterStaleChunk.afterMessageId)

        val afterStaleTool = reduceToolUseEvent(steered, jsonObj("""{"botId":"b1","turnId":"s1:2:1000","sessionId":"s1","turn":2,"afterMessageId":"u1","tool":"shell","seq":1}"""), nowMs = 2100L)
        assertEquals("s1:2:2000:s1", afterStaleTool.turnId)
        assertEquals("u2", afterStaleTool.afterMessageId)

        // Same-epoch turn_steered preserves streamed output without blanking.
        val streaming = reduceTurnChunkEvent(steered, jsonObj("""{"botId":"b1","turnId":"s1:2:2000:s1","sessionId":"s1","turn":2,"chunk":"Post-steer stream"}"""), nowMs = 2200L)!!
        val sameEpoch = reduceTurnSteeredEvent(
            existing = streaming,
            p = jsonObj("""{"botId":"b1","messageId":"u2","sessionId":"s1","turn":2,"turnId":"s1:2:2000:s1","afterMessageId":"u2"}"""),
            nowMs = 2200L,
        )!!
        assertEquals("Post-steer stream", sameEpoch.text)
        assertEquals("u2", sameEpoch.afterMessageId)

        // Task steer events must be ignored for bot liveTurn.
        val taskIgnored = reduceTurnSteeredEvent(
            existing = streaming,
            p = jsonObj("""{"botId":"b1","taskId":"tsk_1","messageId":"u9","turnId":"s1:2:9999:s9"}"""),
            nowMs = 2300L,
        )
        assertEquals(streaming, taskIgnored)
    }
}
