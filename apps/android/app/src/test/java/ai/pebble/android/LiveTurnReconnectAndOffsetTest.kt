package ai.pebble.android

import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.LiveTurn
import ai.pebble.android.data.SessionRecord
import ai.pebble.android.data.SseCursorTracker
import ai.pebble.android.data.SseObserveAction
import ai.pebble.android.data.coalesceChunkBatch
import ai.pebble.android.data.hasTerminalAssistantReplyForEventPayload
import ai.pebble.android.data.hasTerminalAssistantReplyForTurn
import ai.pebble.android.data.isSameLiveTurnIdentity
import ai.pebble.android.data.isTerminalAssistantMessage
import ai.pebble.android.data.mergeChunkWithUtf16Offset
import ai.pebble.android.data.mergeLiveTurnStatus
import ai.pebble.android.data.optNonNegIntField
import ai.pebble.android.data.reconcileBotsAgainstTerminalReplies
import ai.pebble.android.data.reduceToolUseEvent
import ai.pebble.android.data.reduceTurnChunkBatch
import ai.pebble.android.data.reduceTurnChunkEvent
import ai.pebble.android.data.reduceTurnSteeredEvent
import ai.pebble.android.data.shouldConvergeBotIdleOnDurableReply
import ai.pebble.android.data.strField
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class LiveTurnReconnectAndOffsetTest {
    private fun jsonObj(raw: String): JsonObject = HubJson.parseToJsonElement(raw).jsonObject

    @Test
    fun sseCursorTrackerDropsReplayFramesAtOrBelowBootstrapSeqWithoutResyncLoop() {
        val tracker = SseCursorTracker()
        assertEquals(SseObserveAction.DELIVER, tracker.observeEvent("bot_status", "ep1:50", 50L))
        assertEquals("ep1:50", tracker.lastEventId)

        // Foreground resume / resync fetches bootstrap at seq 90.
        tracker.seedFromBootstrap(eventCursor = "ep1:90", eventSeq = 90L)
        assertEquals("ep1:90", tracker.lastEventId)
        assertEquals("ep1", tracker.lastEpoch)
        assertEquals(90L, tracker.lastSeq)
        assertEquals(90L, tracker.bootstrapSeq)

        // In-flight replay frames <= 90 must be dropped cleanly without regressing lastSeq or requesting resync.
        assertTrue(tracker.isStaleBelowBootstrap("ep1", 51L))
        assertTrue(tracker.isStaleBelowBootstrap("ep1", 90L))
        assertFalse(tracker.isStaleBelowBootstrap("ep1", 91L))

        assertEquals(SseObserveAction.DROP_STALE, tracker.observeEvent("bot_status", "ep1:51", 51L))
        assertEquals(SseObserveAction.DROP_STALE, tracker.observeEvent("turn_chunk", "ep1:89", 89L))
        assertEquals(SseObserveAction.DROP_STALE, tracker.observeEvent("message", "ep1:90", 90L))
        assertEquals("ep1:90", tracker.lastEventId)
        assertEquals(90L, tracker.lastSeq)

        // Next live event (91) delivers cleanly with zero gap.
        assertEquals(SseObserveAction.DELIVER, tracker.observeEvent("message", "ep1:91", 91L))
        assertEquals("ep1:91", tracker.lastEventId)
        assertEquals(91L, tracker.lastSeq)

        // New epoch after server restart resets bootstrap floor and triggers resync.
        assertEquals(SseObserveAction.DELIVER_AND_RESYNC, tracker.observeEvent("bot_status", "ep2:1", 1L))
        assertEquals("ep2", tracker.lastEpoch)
        assertEquals(1L, tracker.lastSeq)
        assertEquals(0L, tracker.bootstrapSeq)
    }

    @Test
    fun sseCursorTrackerDropsReplayFramesWhenSeededWithNumericSeqOnly() {
        val tracker = SseCursorTracker()
        tracker.seedFromBootstrap(eventCursor = null, eventSeq = 40L)
        assertEquals(40L, tracker.lastSeq)
        assertEquals(SseObserveAction.DROP_STALE, tracker.observeEvent("turn_chunk", "39", 39L))
        assertEquals(SseObserveAction.DROP_STALE, tracker.observeEvent("turn_chunk", "40", 40L))
        assertEquals(SseObserveAction.DELIVER, tracker.observeEvent("turn_chunk", "41", 41L))
        assertEquals(41L, tracker.lastSeq)
    }

    @Test
    fun mergeChunkWithUtf16OffsetIsIdempotentAcrossChineseAndEmojiSurrogates() {
        // "Hello " (6) + "世界" (2) + "🚀" (2 UTF-16 code units) + "!" (1) = 11 UTF-16 code units
        val (t1, o1) = mergeChunkWithUtf16Offset("", null, "Hello ", 0)
        assertEquals("Hello ", t1)
        assertEquals(6, o1)

        // Exact duplicate ignored
        val (tDup, oDup) = mergeChunkWithUtf16Offset(t1, o1, "Hello ", 0)
        assertEquals("Hello ", tDup)
        assertEquals(6, oDup)

        // Partial overlap with Chinese + surrogate-pair emoji ("lo 世界🚀" starts at offset 3)
        val (t2, o2) = mergeChunkWithUtf16Offset(tDup, oDup, "lo 世界🚀", 3)
        assertEquals("Hello 世界🚀", t2)
        assertEquals(10, o2)
        assertEquals(10, t2.length)

        // Replayed chunk fully covered by emoji boundary ("世界🚀" at offset 6 -> end 10 <= 10)
        val (t3, o3) = mergeChunkWithUtf16Offset(t2, o2, "世界🚀", 6)
        assertEquals("Hello 世界🚀", t3)
        assertEquals(10, o3)

        // Partial overlap right across emoji ("🚀!" at offset 8 -> overlap 2 -> suffix "!")
        val (t4, o4) = mergeChunkWithUtf16Offset(t3, o3, "🚀!", 8)
        assertEquals("Hello 世界🚀!", t4)
        assertEquals(11, o4)

        // Legacy server (null offset) appends backward-compatibly
        val (legacyText, legacyOff) = mergeChunkWithUtf16Offset("abc", null, "def", null)
        assertEquals("abcdef", legacyText)
        assertNull(legacyOff)
    }

    @Test
    fun reduceTurnChunkEventMergesSnapshotAndOverlappingReplayIdempotently() {
        // Hydrated from bootstrap snapshot with Chinese + emoji text and UTF-16 offsets
        val snapshot = LiveTurn(
            turnId = "s1:4:1000",
            sessionId = "s1",
            turn = 4,
            startedAt = 1000L,
            text = "你好🚀",
            textOffset = 4,
            segmentSeq = 1L,
            interimKind = "prose",
            interimText = "你好🚀",
            interimOffset = 4,
        )
        assertEquals(4, "你好🚀".length)

        // Replayed chunk fully inside snapshot (offset 0, "你好") is ignored
        val afterDup = reduceTurnChunkEvent(
            existing = snapshot,
            p = jsonObj("""{"botId":"b1","turnId":"s1:4:1000","sessionId":"s1","turn":4,"segmentSeq":1,"interimKind":"prose","chunk":"你好","textOffset":0,"interimOffset":0}"""),
            nowMs = 1100L,
        )!!
        assertEquals("你好🚀", afterDup.text)
        assertEquals("你好🚀", afterDup.interimText)
        assertEquals(4, afterDup.textOffset)
        assertEquals(4, afterDup.interimOffset)

        // Overlapping chunk ("好🚀世界" at offset 1 -> uncovered suffix "世界") appends only "世界"
        val afterOverlap = reduceTurnChunkEvent(
            existing = afterDup,
            p = jsonObj("""{"botId":"b1","turnId":"s1:4:1000","sessionId":"s1","turn":4,"segmentSeq":1,"interimKind":"prose","chunk":"好🚀世界","textOffset":1,"interimOffset":1}"""),
            nowMs = 1200L,
        )!!
        assertEquals("你好🚀世界", afterOverlap.text)
        assertEquals("你好🚀世界", afterOverlap.interimText)
        assertEquals(6, afterOverlap.textOffset)
        assertEquals(6, afterOverlap.interimOffset)

        // LiveTurn JSON round-trip preserves optional textOffset / interimOffset and decodes legacy payloads
        val decodedNew = HubJson.decodeFromString<LiveTurn>(
            """{"turnId":"s1:4:1000","text":"你好🚀","textOffset":4,"interimText":"你好🚀","interimOffset":4}""",
        )
        assertEquals(4, decodedNew.textOffset)
        assertEquals(4, decodedNew.interimOffset)

        val decodedLegacy = HubJson.decodeFromString<LiveTurn>(
            """{"turnId":"s1:4:1000","text":"legacy"}""",
        )
        assertNull(decodedLegacy.textOffset)
        assertNull(decodedLegacy.interimOffset)

        // mergeLiveTurnStatus preserves monotonic textOffset / interimOffset
        val mergedStatus = mergeLiveTurnStatus(
            existing = afterOverlap,
            incoming = snapshot, // older snapshot must not regress
        )!!
        assertEquals("你好🚀世界", mergedStatus.text)
        assertEquals(6, mergedStatus.textOffset)
        assertEquals("你好🚀世界", mergedStatus.interimText)
        assertEquals(6, mergedStatus.interimOffset)
    }

    @Test
    fun coalesceChunkBatchAndReduceTurnChunkBatchPreserveStartOffsetAndDedupOverlaps() {
        val batch = coalesceChunkBatch(
            listOf(
                "turn_chunk" to jsonObj("""{"botId":"b1","turnId":"s1:1:1000","segmentSeq":1,"interimKind":"prose","chunk":"Hello ","textOffset":0,"interimOffset":0}"""),
                // Duplicate chunk in same 50ms window
                "turn_chunk" to jsonObj("""{"botId":"b1","turnId":"s1:1:1000","segmentSeq":1,"interimKind":"prose","chunk":"Hello ","textOffset":0,"interimOffset":0}"""),
                // Partial overlap chunk ("lo 世界🚀" at offset 3)
                "turn_chunk" to jsonObj("""{"botId":"b1","turnId":"s1:1:1000","segmentSeq":1,"interimKind":"prose","chunk":"lo 世界🚀","textOffset":3,"interimOffset":3}"""),
                // Continuation chunk ("!" at offset 10)
                "turn_chunk" to jsonObj("""{"botId":"b1","turnId":"s1:1:1000","segmentSeq":1,"interimKind":"prose","chunk":"!","textOffset":10,"interimOffset":10}"""),
            ),
        )
        assertEquals(1, batch.size)
        assertEquals("Hello 世界🚀!", batch[0].second.strField("chunk"))
        assertEquals(0, batch[0].second.optNonNegIntField("textOffset"))
        assertEquals(0, batch[0].second.optNonNegIntField("interimOffset"))

        val reduced = reduceTurnChunkEvent(null, batch[0].second, nowMs = 1000L)!!
        assertEquals("Hello 世界🚀!", reduced.text)
        assertEquals("Hello 世界🚀!", reduced.interimText)
        assertEquals(11, reduced.textOffset)
        assertEquals(11, reduced.interimOffset)

        // reduceTurnChunkBatch also handles contiguous + overlapping + duplicate frames cleanly
        val batchReduced = reduceTurnChunkBatch(
            existing = null,
            events = listOf(
                jsonObj("""{"botId":"b1","turnId":"s1:2:1000","segmentSeq":1,"interimKind":"prose","chunk":"A","textOffset":0,"interimOffset":0}"""),
                jsonObj("""{"botId":"b1","turnId":"s1:2:1000","segmentSeq":1,"interimKind":"prose","chunk":"B🚀","textOffset":1,"interimOffset":1}"""),
                jsonObj("""{"botId":"b1","turnId":"s1:2:1000","segmentSeq":1,"interimKind":"prose","chunk":"B🚀","textOffset":1,"interimOffset":1}"""),
                jsonObj("""{"botId":"b1","turnId":"s1:2:1000","segmentSeq":1,"interimKind":"prose","chunk":"🚀C","textOffset":2,"interimOffset":2}"""),
            ),
            nowMs = 2000L,
        )!!
        assertEquals("AB🚀C", batchReduced.text)
        assertEquals("AB🚀C", batchReduced.interimText)
        assertEquals(5, batchReduced.textOffset)
        assertEquals(5, batchReduced.interimOffset)
    }

    @Test
    fun terminalAssistantDetectionAndAntiResurrectionRespectTurnAndSteerBoundaries() {
        val u5 = ChatMessage(id = "u5", role = "user", sessionId = "s1", turn = 5, text = "hello")
        val midProgress = ChatMessage(id = "a5_mid", role = "assistant", sessionId = "s1", turn = 5, text = "Working on it...")
        val terminal5 = ChatMessage(id = "a5_final", role = "assistant", sessionId = "s1", turn = 5, text = "Done!", durationMs = 1200.0)

        assertFalse(isTerminalAssistantMessage(midProgress))
        assertTrue(isTerminalAssistantMessage(terminal5))

        // Mid-turn progress message must NOT trigger anti-resurrection.
        assertFalse(hasTerminalAssistantReplyForTurn(listOf(u5, midProgress), sessionId = "s1", turn = 5, afterMessageId = "u5"))

        // Once terminal assistant reply exists for turn 5, turn 5 events are blocked.
        val doneMsgs = listOf(u5, midProgress, terminal5)
        assertTrue(hasTerminalAssistantReplyForTurn(doneMsgs, sessionId = "s1", turn = 5, afterMessageId = "u5"))
        assertTrue(hasTerminalAssistantReplyForTurn(doneMsgs, sessionId = null, turn = null, turnId = "s1:5:1000"))
        assertTrue(
            hasTerminalAssistantReplyForEventPayload(
                doneMsgs,
                jsonObj("""{"botId":"b1","turnId":"s1:5:1000","sessionId":"s1","turn":5,"chunk":"late replay"}"""),
            ),
        )

        // Turn 6 is NOT blocked by Turn 5's terminal reply.
        assertFalse(hasTerminalAssistantReplyForTurn(doneMsgs, sessionId = "s1", turn = 6))

        // Post-steer epoch anchored at u5_steer AFTER pre-steer assistant checkpoint is NOT blocked.
        val u5Steer = ChatMessage(id = "u5_steer", role = "user", sessionId = "s1", turn = 5, text = "change plan", steered = true)
        val steeredMsgs = listOf(u5, terminal5, u5Steer)
        assertFalse(
            hasTerminalAssistantReplyForTurn(
                steeredMsgs,
                sessionId = "s1",
                turn = 5,
                afterMessageId = "u5_steer",
                turnId = "s1:5:2000:s1",
            ),
        )
        // Stale pre-steer epoch anchored at u5 IS blocked.
        assertTrue(
            hasTerminalAssistantReplyForTurn(
                steeredMsgs,
                sessionId = "s1",
                turn = 5,
                afterMessageId = "u5",
                turnId = "s1:5:1000",
            ),
        )
    }

    @Test
    fun reconcileBotsAndIdleConvergenceClearStaleBusyWithoutTouchingNewerTurns() {
        val terminal5 = ChatMessage(id = "a5", role = "assistant", sessionId = "s1", turn = 5, text = "Finished", durationMs = 950.0)
        val liveTurn5 = LiveTurn(turnId = "s1:5:1000", sessionId = "s1", turn = 5, startedAt = 1000L, text = "Finished")
        val liveTurn6 = LiveTurn(turnId = "s1:6:2000", sessionId = "s1", turn = 6, startedAt = 2000L, text = "Next turn")

        val staleBot = BotStatus(id = "b1", busy = true, liveTurn = liveTurn5)
        val activeNextBot = BotStatus(id = "b2", busy = true, liveTurn = liveTurn6)

        val sanitized = reconcileBotsAgainstTerminalReplies(
            bots = listOf(staleBot, activeNextBot),
            messagesByBot = mapOf("b1" to listOf(terminal5), "b2" to listOf(terminal5)),
        )
        assertFalse(sanitized[0].isBusy)
        assertNull(sanitized[0].liveTurn)
        assertTrue(sanitized[1].isBusy)
        assertEquals("s1:6:2000", sanitized[1].liveTurn?.turnId)

        // shouldConvergeBotIdleOnDurableReply clears stale busy for turn 5, but preserves busy for turn 6.
        assertTrue(
            shouldConvergeBotIdleOnDurableReply(
                bot = staleBot,
                messages = listOf(terminal5),
                activeLiveTurn = null,
                clearedLiveTurn = liveTurn5,
                terminalMessage = terminal5,
            ),
        )
        assertFalse(
            shouldConvergeBotIdleOnDurableReply(
                bot = activeNextBot,
                messages = listOf(terminal5),
                activeLiveTurn = liveTurn6,
                clearedLiveTurn = null,
                terminalMessage = terminal5,
            ),
        )
        // Bot with null liveTurn whose session already advanced to turn 6 must not be cleared by late turn 5 message.
        val botTurn6NoLive = BotStatus(id = "b3", busy = true, session = SessionRecord(id = "s1", turnCount = 6))
        assertFalse(
            shouldConvergeBotIdleOnDurableReply(
                bot = botTurn6NoLive,
                messages = listOf(terminal5),
                activeLiveTurn = null,
                clearedLiveTurn = null,
                terminalMessage = terminal5,
            ),
        )
        // Bot with null liveTurn still on turn 5 IS converged to idle by turn 5 terminal message.
        val botTurn5NoLive = BotStatus(id = "b3", busy = true, session = SessionRecord(id = "s1", turnCount = 5))
        assertTrue(
            shouldConvergeBotIdleOnDurableReply(
                bot = botTurn5NoLive,
                messages = listOf(terminal5),
                activeLiveTurn = null,
                clearedLiveTurn = null,
                terminalMessage = terminal5,
            ),
        )
    }

    @Test
    fun mergeLiveTurnStatusRejectsStaleSlidingWindowSnapshotByUtf16Offset() {
        val newerTail = "a".repeat(65532) + "TAIL"
        val olderTail = "b".repeat(65532) + "OLD!"
        val existing = LiveTurn(
            turnId = "s1:9:1000",
            sessionId = "s1",
            turn = 9,
            startedAt = 1000L,
            text = newerTail,
            segmentSeq = 1L,
            interimKind = "prose",
            interimText = newerTail,
            textOffset = 70004,
            interimOffset = 70004,
        )
        val staleSnapshot = existing.copy(
            text = olderTail,
            interimText = olderTail,
            textOffset = 70000,
            interimOffset = 70000,
        )
        val merged = mergeLiveTurnStatus(existing, staleSnapshot)
        assertNotNull(merged)
        assertEquals(newerTail, merged?.text)
        assertEquals(70004, merged?.textOffset)
        assertEquals(newerTail, merged?.interimText)
        assertEquals(70004, merged?.interimOffset)
    }

    @Test
    fun crossTurnIdentityIsolationResetsProseAndTimerAcrossAnchorTurnAndHandoffBoundaries() {
        val turn1 = LiveTurn(
            turnId = "s1:1:1000",
            sessionId = "s1",
            turn = 1,
            startedAt = 1000L,
            afterMessageId = "u1",
            text = "Dispatching background check now.",
            segmentSeq = 1L,
            interimKind = "prose",
            interimText = "Dispatching background check now.",
        )

        // Handoff guard rejects empty turnId from merging into held Turn 1.
        assertFalse(isSameLiveTurnIdentity(turn1, "", "s1", null, null, currentInHandoff = true))

        // tool_use anchored to u2 (even without turnId) resets prose and startedAt timer.
        val afterTool = reduceToolUseEvent(
            existing = turn1,
            p = jsonObj("""{"botId":"alpha","tool":"task_spawn","seq":1,"afterMessageId":"u2","startedAt":9000}"""),
            nowMs = 9000L,
        )
        assertEquals("u2", afterTool.afterMessageId)
        assertEquals("task_spawn", afterTool.lastTool)
        assertEquals("", afterTool.text.orEmpty())
        assertTrue(afterTool.interimText.isNullOrEmpty())
        assertEquals(9000L, afterTool.startedAt)

        // turn_steered moving anchor u1 -> u2 even with matching turnId resets prose and timer.
        val afterSteer = reduceTurnSteeredEvent(
            existing = turn1,
            p = jsonObj("""{"botId":"alpha","messageId":"u2","sessionId":"s1","turn":1,"turnId":"s1:1:1000","afterMessageId":"u2","startedAt":15000}"""),
            nowMs = 15000L,
        )
        assertNotNull(afterSteer)
        assertEquals("u2", afterSteer?.afterMessageId)
        assertTrue(afterSteer?.text.isNullOrEmpty())
        assertTrue(afterSteer?.interimText.isNullOrEmpty())
        assertEquals(15000L, afterSteer?.startedAt)

        // Post-steer :s1 event must not be dropped by pre-steer checkpoint before u2 lands.
        val u1 = ChatMessage(id = "u1", role = "user", sessionId = "s1", turn = 1, text = "status?")
        val ckpt = ChatMessage(id = "a1_ckpt", role = "assistant", sessionId = "s1", turn = 1, text = "Pre-steer", durationMs = 800.0)
        assertFalse(
            hasTerminalAssistantReplyForTurn(
                messages = listOf(u1, ckpt),
                sessionId = "s1",
                turn = 1,
                afterMessageId = "u2_not_yet_landed",
                turnId = "s1:1:2000:s1",
            ),
        )
        // Unnumbered Turn 1 reply must not drop Turn 2 events before u2 lands.
        val unnum = ChatMessage(id = "a1_unnum", role = "assistant", sessionId = "s1", turn = null, text = "Turn 1", durationMs = 800.0)
        assertFalse(
            hasTerminalAssistantReplyForTurn(
                messages = listOf(u1, unnum),
                sessionId = "s1",
                turn = 2,
                afterMessageId = "u2_not_yet_landed",
                turnId = "s1:2:2000",
            ),
        )
    }
}
