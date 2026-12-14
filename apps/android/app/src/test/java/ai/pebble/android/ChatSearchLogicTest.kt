package ai.pebble.android

import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.HistoryHit
import ai.pebble.android.data.historySearchPath
import ai.pebble.android.ui.chat.ChatSearchHit
import ai.pebble.android.ui.chat.TimelineEntry
import ai.pebble.android.ui.chat.annotateHits
import ai.pebble.android.ui.chat.countNewSince
import ai.pebble.android.ui.chat.entriesBelowViewport
import ai.pebble.android.ui.chat.highlightRanges
import ai.pebble.android.ui.chat.hitPosition
import ai.pebble.android.ui.chat.isChatTailKey
import ai.pebble.android.ui.chat.jumpBadgeLabel
import ai.pebble.android.ui.chat.lazyIndexForEntry
import ai.pebble.android.ui.chat.searchHitPeerId
import ai.pebble.android.ui.chat.shouldFollowHistorySync
import ai.pebble.android.ui.chat.shouldShowJumpToLatest
import ai.pebble.android.ui.chat.stepHit
import ai.pebble.android.ui.chat.timelineIndexByMessageId
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ChatSearchLogicTest {
    private fun msg(id: String, role: String = "user") = ChatMessage(id = id, role = role)
    private fun hit(id: String, role: String = "assistant", from: String? = null, to: String? = null) =
        HistoryHit(messageId = id, role = role, from = from, to = to)

    @Test
    fun historyPathEncodesQueryAndLimits() {
        assertEquals(
            "/api/bots/bot%201/history?query=a%26b%20c&limit=50&maxChars=160",
            historySearchPath("bot 1", "a&b c"),
        )
    }

    @Test
    fun loadedHitsMapToTimelineEntriesIncludingCollabChips() {
        val entries = listOf(
            TimelineEntry.Message(msg("m1")),
            TimelineEntry.Collab("collab_c1", "peer", listOf(msg("c1", "bot_out"), msg("c2", "bot_in")), null),
            TimelineEntry.Message(msg("m2", "agent_reply")),
        )
        val index = timelineIndexByMessageId(entries)
        val hits = annotateHits(listOf(hit("m2"), hit("c2"), hit("old")), index)
        assertEquals(listOf(2, 1, null), hits.map { it.entryIndex })
        assertEquals(listOf(true, true, false), hits.map { it.loaded })
    }

    @Test
    fun stepAndPositionSkipUnloadedHits() {
        // Newest first: index 0 is the newest hit.
        val hits = listOf(
            ChatSearchHit(hit("a"), 9),
            ChatSearchHit(hit("b"), null),
            ChatSearchHit(hit("c"), 4),
            ChatSearchHit(hit("d"), 1),
        )
        assertEquals(0, stepHit(hits, -1, older = true))
        assertEquals(2, stepHit(hits, 0, older = true))
        assertEquals(3, stepHit(hits, 2, older = true))
        assertEquals(3, stepHit(hits, 3, older = true))
        assertEquals(2, stepHit(hits, 3, older = false))
        assertEquals(0, stepHit(hits, 2, older = false))
        assertEquals(3, stepHit(hits, -1, older = false))

        assertEquals("0/3", hitPosition(hits, -1).label)
        assertEquals("1/3", hitPosition(hits, 0).label)
        assertEquals("2/3", hitPosition(hits, 2).label)
        assertEquals("3/3", hitPosition(hits, 3).label)

        val none = listOf(ChatSearchHit(hit("x"), null))
        assertEquals(-1, stepHit(none, -1, older = true))
        assertEquals(0, hitPosition(none, -1).total)
    }

    @Test
    fun highlightIsCaseInsensitive() {
        assertEquals(listOf(0..2, 8..10), highlightRanges("Foo bar foo", "fOO"))
        assertTrue(highlightRanges("abc", " ").isEmpty())
        assertTrue(highlightRanges("abc", "zz").isEmpty())
    }

    @Test
    fun peerIdForCollaborationHits() {
        assertEquals("peer", searchHitPeerId(hit("1", "bot_in", from = "bot:peer")))
        assertEquals("other", searchHitPeerId(hit("2", "bot_out", to = "other")))
        assertNull(searchHitPeerId(hit("3", "assistant", from = "bot:peer")))
    }

    @Test
    fun newMessageCountIgnoresBaselineAndHiddenRoles() {
        val messages = listOf(
            msg("a"),
            msg("b", "assistant"),
            msg("c", "context_rotation"),
            msg("d", "internal"),
            msg("e", "agent_reply"),
            msg("f", "bot_in"),
        )
        assertEquals(0, countNewSince(null, messages))
        assertEquals(3, countNewSince(setOf("a"), messages))
        assertEquals(0, countNewSince(messages.map { it.id }.toSet(), messages))
    }

    @Test
    fun jumpButtonVisibility() {
        val byKey = mapOf("m0" to 0, "m1" to 1, "m2" to 2, "m3" to 3)
        assertEquals(0, entriesBelowViewport(listOf("m2", "m3", "bottom_pad"), byKey, 3))
        assertEquals(0, entriesBelowViewport(listOf("m3"), byKey, 3))
        assertEquals(1, entriesBelowViewport(listOf("m1", "m2"), byKey, 3))
        assertEquals(3, entriesBelowViewport(listOf("m0"), byKey, 3))
        assertEquals(0, entriesBelowViewport(listOf("m0", "apr_1"), byKey, 3))
        assertEquals(0, entriesBelowViewport(emptyList(), byKey, 3))

        assertFalse(shouldShowJumpToLatest(0, 5))
        assertFalse(shouldShowJumpToLatest(1, 0))
        assertTrue(shouldShowJumpToLatest(1, 1))
        assertTrue(shouldShowJumpToLatest(2, 0))
        assertEquals("7", jumpBadgeLabel(7))
        assertEquals("99+", jumpBadgeLabel(120))
    }

    @Test
    fun lazyIndexSkipsMidListLiveCard() {
        assertEquals(2, lazyIndexForEntry(2, null, 5))
        assertEquals(2, lazyIndexForEntry(2, 5, 5))
        assertEquals(1, lazyIndexForEntry(1, 3, 5))
        assertEquals(4, lazyIndexForEntry(3, 3, 5))
    }

    @Test
    fun syncIndicatorCountsAsTailAndFollowsHistorySync() {
        val byKey = mapOf("m0" to 0, "m1" to 1, "m2" to 2, "m3" to 3)
        assertTrue(isChatTailKey("sync_indicator"))
        assertEquals(0, entriesBelowViewport(listOf("m0", "sync_indicator"), byKey, 3))
        assertTrue(shouldFollowHistorySync(hasUserScrolledAway = false, hasTopScrollRequest = false, isSearchJumping = false))
        assertFalse(shouldFollowHistorySync(hasUserScrolledAway = true, hasTopScrollRequest = false, isSearchJumping = false))
        assertFalse(shouldFollowHistorySync(hasUserScrolledAway = false, hasTopScrollRequest = true, isSearchJumping = false))
        assertFalse(shouldFollowHistorySync(hasUserScrolledAway = false, hasTopScrollRequest = false, isSearchJumping = true))
    }
}
