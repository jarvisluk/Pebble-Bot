package ai.pebble.android

import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.LiveTurn
import ai.pebble.android.data.LiveTurnSegment
import ai.pebble.android.data.LiveTurnStep
import ai.pebble.android.data.carryOverLiveProseExpandedState
import ai.pebble.android.data.clearLiveProseExpandedKeysForTurn
import ai.pebble.android.data.findDurableAssistantForLiveTurn
import ai.pebble.android.data.hasDurableReplyForLiveTurn
import ai.pebble.android.data.liveProseBubbleExpandKey
import ai.pebble.android.data.liveTurnProseTurnKey
import ai.pebble.android.data.runLiveTurnHandoff
import ai.pebble.android.data.trailingLiveProseSegment
import ai.pebble.android.ui.chat.shouldCollapseBubbleText
import ai.pebble.android.ui.chat.shouldCollapseMessage
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class MessageBubbleCollapseTest {
    @Test
    fun emptyTextDoesNotCollapse() {
        assertFalse(shouldCollapseBubbleText(""))
    }

    @Test
    fun shortTextDoesNotCollapse() {
        assertFalse(shouldCollapseBubbleText("Hello, world!"))
    }

    @Test
    fun charThresholdBoundary() {
        assertFalse(shouldCollapseBubbleText("a".repeat(450)))
        assertTrue(shouldCollapseBubbleText("a".repeat(451)))
    }

    @Test
    fun newlineThresholdBoundary() {
        assertFalse(shouldCollapseBubbleText("line\n".repeat(11) + "last"))
        assertTrue(shouldCollapseBubbleText("line\n".repeat(12) + "last"))
    }

    @Test
    fun longAssistantAndUserMessagesCollapse() {
        val longText = "a".repeat(460)
        assertTrue(shouldCollapseMessage("assistant", longText))
        assertTrue(shouldCollapseMessage("user", longText))
        assertFalse(shouldCollapseMessage("assistant", "short reply"))
        assertFalse(shouldCollapseMessage("user", "short user prompt"))
        assertFalse(shouldCollapseMessage("system", longText))
        assertFalse(shouldCollapseMessage("card", longText))
    }

    @Test
    fun carryOverCopiesTrailingProseExpandStateToPersistedAssistantAndCleansLiveKeys() {
        val expanded = mutableMapOf<String, Boolean>()
        val live = LiveTurn(
            turnId = "s1:2:1000",
            sessionId = "s1",
            turn = 2,
            startedAt = 1000L,
            segments = listOf(
                LiveTurnSegment(seq = 1L, kind = "prose", text = "Intermediate update", createdAt = 1010L, order = 1L),
            ),
            steps = listOf(
                LiveTurnStep(seq = 1L, kind = "tool", tool = "read_file", createdAt = 1020L, order = 2L),
            ),
            segmentSeq = 2L,
            interimKind = "prose",
            interimText = "Final long answer",
            interimOrder = 3L,
        )
        val seg1Key = liveProseBubbleExpandKey(liveTurnProseTurnKey(live.turnId, "alpha"), "seg_1")
        val seg2Key = liveProseBubbleExpandKey(liveTurnProseTurnKey(live.turnId, "alpha"), "seg_2")
        val unrelatedKey = "msg_existing_1"
        expanded[seg1Key] = true
        expanded[seg2Key] = true
        expanded[unrelatedKey] = true

        val durable = ChatMessage(id = "msg_final_2", botId = "alpha", sessionId = "s1", turn = 2, role = "assistant", text = "Final long answer")
        val carried = carryOverLiveProseExpandedState(expanded, "alpha", live, durable, clearLiveKeys = true)

        assertTrue(carried)
        assertEquals(true, expanded["msg_final_2"])
        assertEquals(true, expanded[unrelatedKey])
        assertFalse(seg1Key in expanded)
        assertFalse(seg2Key in expanded)
    }

    @Test
    fun carryOverIgnoresEarlierIntermediateProseWhenTrailingProseWasNotExpanded() {
        val expanded = mutableMapOf<String, Boolean>()
        val live = LiveTurn(
            turnId = "s1:2:1000",
            sessionId = "s1",
            turn = 2,
            startedAt = 1000L,
            segments = listOf(
                LiveTurnSegment(seq = 1L, kind = "prose", text = "Intermediate update", createdAt = 1010L, order = 1L),
            ),
            steps = listOf(
                LiveTurnStep(seq = 1L, kind = "tool", tool = "read_file", createdAt = 1020L, order = 2L),
            ),
            segmentSeq = 2L,
            interimKind = "prose",
            interimText = "Final long answer",
            interimOrder = 3L,
        )
        val seg1Key = liveProseBubbleExpandKey(liveTurnProseTurnKey(live.turnId, "alpha"), "seg_1")
        expanded[seg1Key] = true

        val durable = ChatMessage(id = "msg_final_2", botId = "alpha", sessionId = "s1", turn = 2, role = "assistant", text = "Final long answer")
        val carried = carryOverLiveProseExpandedState(expanded, "alpha", live, durable, clearLiveKeys = true)

        assertFalse(carried)
        assertFalse("msg_final_2" in expanded)
        assertFalse(seg1Key in expanded)
    }

    @Test
    fun clearLiveProseKeysDoesNotCollideAcrossSteerEpochs() {
        val expanded = mutableMapOf<String, Boolean>()
        val preSteerKey = liveProseBubbleExpandKey("s1:2", "seg_1")
        val steeredKey = liveProseBubbleExpandKey("s1:2:s1", "seg_1")
        expanded[preSteerKey] = true
        expanded[steeredKey] = true

        clearLiveProseExpandedKeysForTurn(expanded, "s1:2")

        assertFalse(preSteerKey in expanded)
        assertEquals(true, expanded[steeredKey])
    }

    @Test
    fun trailingLiveProseSegmentDistinguishesTrailingProseFromPreToolProse() {
        val preToolOnly = LiveTurn(
            turnId = "s1:3:1000",
            startedAt = 1000L,
            segments = listOf(
                LiveTurnSegment(seq = 1L, kind = "prose", text = "Checking files first", createdAt = 1010L, order = 1L),
            ),
            steps = listOf(
                LiveTurnStep(seq = 1L, kind = "tool", tool = "grep", createdAt = 1020L, order = 2L),
            ),
        )
        assertNull(trailingLiveProseSegment(preToolOnly, "Completely different final answer"))
        assertEquals("seg_1", trailingLiveProseSegment(preToolOnly, "Checking files first")?.id)
    }

    @Test
    fun findDurableAssistantAndDelayedHandoffCarryOverAtomically() = runBlocking {
        val u1 = ChatMessage(id = "u1", role = "user", sessionId = "s1", turn = 1, text = "q1")
        val a1 = ChatMessage(id = "a1", role = "assistant", sessionId = "s1", turn = 1, text = "r1")
        val u2 = ChatMessage(id = "u2", role = "user", sessionId = "s1", turn = 2, text = "q2")
        val r2 = ChatMessage(id = "r2", role = "agent_reply", sessionId = "s1", turn = 2, text = "trace")
        val a2 = ChatMessage(id = "a2", role = "assistant", sessionId = "s1", turn = 2, text = "r2 final")
        val live = LiveTurn(
            turnId = "s1:2:1000",
            sessionId = "s1",
            turn = 2,
            afterMessageId = "u2",
            segmentSeq = 1L,
            interimKind = "prose",
            interimText = "r2 final",
        )

        assertNull(findDurableAssistantForLiveTurn(listOf(u1, a1, u2), live))
        assertNull(findDurableAssistantForLiveTurn(listOf(u1, a1, u2, r2), live))
        assertEquals("a2", findDurableAssistantForLiveTurn(listOf(u1, a1, u2, a2, r2), live)?.id)

        val msgs = mutableListOf(u1, a1, u2)
        val expanded = mutableMapOf(liveProseBubbleExpandKey("s1:2:1000", "seg_1") to true)
        var cleared = false

        runLiveTurnHandoff(
            delaysMs = longArrayOf(0L, 0L),
            sleep = {},
            isStillHolding = { !cleared },
            hasDurableReply = { hasDurableReplyForLiveTurn(msgs, live) },
            refreshMessages = { msgs.add(a2) },
            clearLiveTurn = {
                val durable = findDurableAssistantForLiveTurn(msgs, live)
                carryOverLiveProseExpandedState(expanded, "alpha", live, durable, clearLiveKeys = true)
                cleared = true
            },
        )

        assertTrue(cleared)
        assertEquals(true, expanded["a2"])
        assertFalse(liveProseBubbleExpandKey("s1:2:1000", "seg_1") in expanded)
    }
}
