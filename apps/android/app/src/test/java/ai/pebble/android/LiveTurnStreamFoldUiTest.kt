package ai.pebble.android

import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.LiveTurn
import ai.pebble.android.data.LiveTurnSegment
import ai.pebble.android.data.LiveTurnStep
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.handleEvent
import ai.pebble.android.data.liveProseBubbleExpandKey
import ai.pebble.android.ui.chat.ChatMessageList
import ai.pebble.android.ui.chat.LiveTurnCard
import ai.pebble.android.ui.chat.TimelineEntry
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.LocalReduceMotion
import ai.pebble.android.ui.theme.PebbleTheme
import android.content.Context
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assert
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.getUnclippedBoundsInRoot
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.height
import androidx.test.core.app.ApplicationProvider
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34], qualifiers = "w411dp-h915dp-xxhdpi")
class LiveTurnStreamFoldUiTest {

    @get:Rule
    val composeRule = createComposeRule()

    private fun jsonObj(raw: String): JsonObject = HubJson.parseToJsonElement(raw).jsonObject

    private fun newStore(): PebbleStore {
        val ctx = ApplicationProvider.getApplicationContext<Context>()
        return PebbleStore(ctx).apply {
            updateLangPref("en")
            inForeground = true
            setActiveChat("alpha")
            bots = listOf(BotStatus(id = "alpha", name = "Alpha", busy = true))
        }
    }

    private val longProseText: String =
        (1..24).joinToString("\n") { "Streaming paragraph line $it with enough detail to exceed fold height cleanly." }

    private val longIntermediateProseText: String =
        (1..20).joinToString("\n") { "Intermediate prose update line $it explaining the analysis before running tools." }

    @Test
    fun shortStreamingProseDoesNotRenderFoldControls() {
        val store = newStore()
        val live = LiveTurn(
            turnId = "s1:1:1000",
            sessionId = "s1",
            turn = 1,
            startedAt = 1000L,
            segmentSeq = 1L,
            interimKind = "prose",
            interimText = "Short streaming reply.",
        )

        composeRule.setContent {
            PebbleTheme(dark = true) {
                CompositionLocalProvider(LocalReduceMotion provides true) {
                    LiveTurnCard(
                        store = store,
                        liveTurn = live,
                        inSidebar = false,
                        compact = true,
                        botId = "alpha",
                    )
                }
            }
        }

        composeRule.onNodeWithTag("chat.liveTurn.prose").assertIsDisplayed()
        composeRule.onNodeWithTag("chat.bubble.foldBody").assertDoesNotExist()
        composeRule.onNodeWithTag("chat.bubble.expandToggle").assertDoesNotExist()
    }

    @Test
    fun longStreamingProseCollapsesAt240DpAndKeepsTailDotVisibleOutsideClip() {
        val store = newStore()
        val live = LiveTurn(
            turnId = "s1:2:1000",
            sessionId = "s1",
            turn = 2,
            startedAt = 1000L,
            segmentSeq = 1L,
            interimKind = "prose",
            interimText = longProseText,
        )

        composeRule.mainClock.autoAdvance = false
        composeRule.setContent {
            PebbleTheme(dark = true) {
                CompositionLocalProvider(LocalReduceMotion provides false) {
                    LiveTurnCard(
                        store = store,
                        liveTurn = live,
                        inSidebar = false,
                        compact = true,
                        botId = "alpha",
                    )
                }
            }
        }

        // Advance frame clock enough for StreamDripPacer to drip past the 450-char / 12-newline threshold.
        composeRule.mainClock.advanceTimeBy(1500L)
        composeRule.waitForIdle()

        composeRule.onNodeWithTag("chat.bubble.expandToggle")
            .assertIsDisplayed()
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "collapsed"))
        composeRule.onNodeWithTag("chat.liveTurn.prose.streamingDot").assertIsDisplayed()

        val collapsedBubbleHeight = composeRule.onNodeWithTag("chat.liveTurn.prose").getUnclippedBoundsInRoot().height
        val dotBottom = composeRule.onNodeWithTag("chat.liveTurn.prose.streamingDot").getUnclippedBoundsInRoot().bottom
        val bubbleBottom = composeRule.onNodeWithTag("chat.liveTurn.prose").getUnclippedBoundsInRoot().bottom
        assertTrue(
            "Collapsed streaming bubble height ($collapsedBubbleHeight) should stay near 240.dp + padding + tail dot",
            collapsedBubbleHeight <= 290.dp,
        )
        assertTrue(
            "Streaming tail dot bottom ($dotBottom) must remain inside bubble bounds ($bubbleBottom) outside 240.dp clip",
            dotBottom <= bubbleBottom,
        )

        // Manual expand increases height well past 240.dp and stores live prose expand key.
        composeRule.onNodeWithTag("chat.bubble.expandToggle").performClick()
        composeRule.mainClock.advanceTimeBy(500L)
        composeRule.waitForIdle()

        val proseKey = liveProseBubbleExpandKey("s1:2:1000", "seg_1")
        assertEquals(true, store.expandedBubbleIds[proseKey])
        composeRule.onNodeWithTag("chat.bubble.expandToggle")
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "expanded"))
        val expandedBubbleHeight = composeRule.onNodeWithTag("chat.liveTurn.prose").getUnclippedBoundsInRoot().height
        assertTrue(
            "Expanded streaming bubble ($expandedBubbleHeight) must be taller than collapsed ($collapsedBubbleHeight)",
            expandedBubbleHeight > collapsedBubbleHeight + 80.dp,
        )
    }

    @Test
    fun archivedIntermediateProseAndActiveTrailingProseCollapseIndependently() {
        val store = newStore()
        val turnId = "s1:3:1000"
        store.expandedReplyKeys[turnId] = true
        val live = LiveTurn(
            turnId = turnId,
            sessionId = "s1",
            turn = 3,
            startedAt = 1000L,
            segments = listOf(
                LiveTurnSegment(seq = 1L, kind = "prose", text = longIntermediateProseText, createdAt = 1010L, order = 1L),
            ),
            steps = listOf(
                LiveTurnStep(seq = 1L, kind = "tool", tool = "read_file", createdAt = 1020L, order = 2L),
            ),
            segmentSeq = 2L,
            interimKind = "prose",
            interimText = longProseText,
            interimOrder = 3L,
        )

        composeRule.setContent {
            PebbleTheme(dark = true) {
                CompositionLocalProvider(LocalReduceMotion provides true) {
                    LiveTurnCard(
                        store = store,
                        liveTurn = live,
                        inSidebar = false,
                        compact = true,
                        botId = "alpha",
                    )
                }
            }
        }

        val toggles = composeRule.onAllNodesWithTag("chat.bubble.expandToggle")
        toggles.assertCountEquals(2)
        toggles[0].assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "collapsed"))
        toggles[1].assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "collapsed"))

        // Expanding only the archived intermediate segment must not expand the trailing active prose segment.
        toggles[0].performClick()
        composeRule.waitForIdle()

        assertEquals(true, store.expandedBubbleIds[liveProseBubbleExpandKey(turnId, "seg_1")])
        assertFalse(store.expandedBubbleIds[liveProseBubbleExpandKey(turnId, "seg_2")] == true)
        toggles[0].assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "expanded"))
        toggles[1].assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "collapsed"))
    }

    @Test
    fun manualExpandCarriesOverAtomicallyOnTurnFinalMessageSseWithoutReCollapse() {
        val store = newStore()
        val userMsg = ChatMessage(id = "u_2", botId = "alpha", sessionId = "s1", turn = 2, role = "user", text = "Explain thoroughly")
        store.setBotMessagesDirect("alpha", listOf(userMsg))
        store.liveTurns["alpha"] = LiveTurn(
            turnId = "s1:2:1000",
            sessionId = "s1",
            turn = 2,
            startedAt = 1000L,
            afterMessageId = "u_2",
            segmentSeq = 1L,
            interimKind = "prose",
            interimText = longProseText,
        )

        composeRule.setContent {
            PebbleTheme(dark = true) {
                CompositionLocalProvider(LocalReduceMotion provides true) {
                    val pal = LocalPalette.current.bot("alpha", 0)
                    val listState = rememberLazyListState()
                    val currentMsgs = store.msgs["alpha"].orEmpty()
                    val entries = currentMsgs.map { TimelineEntry.Message(msg = it) }
                    ChatMessageList(
                        store = store,
                        botId = "alpha",
                        bot = store.bots.firstOrNull { it.id == "alpha" },
                        index = 0,
                        botName = "Alpha",
                        pal = pal,
                        inDesktopSidebar = false,
                        compact = true,
                        listState = listState,
                        timelineEntries = entries,
                        botApprovals = emptyList(),
                        botQuestions = emptyList(),
                        sendErr = "",
                        isEmptyMessages = false,
                        onCollabClick = {},
                        onPreviewMedia = {},
                        onDismissKeyboard = {},
                    )
                }
            }
        }

        // User manually expands streaming prose.
        composeRule.onNodeWithTag("chat.bubble.expandToggle")
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "collapsed"))
            .performClick()
        composeRule.waitForIdle()
        composeRule.onNodeWithTag("chat.bubble.expandToggle")
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "expanded"))

        // Final assistant message SSE arrives -> atomically carries over expanded state and clears liveTurn.
        val escapedBody = longProseText.replace("\n", "\\n")
        composeRule.runOnIdle {
            store.handleEvent(
                type = "message",
                p = jsonObj(
                    """{"id":"a_final_2","botId":"alpha","sessionId":"s1","turn":2,"role":"assistant","text":"$escapedBody","durationMs":1250}""",
                ),
                url = "",
                tok = "",
                seq = 0,
            )
        }
        composeRule.waitForIdle()

        assertNull(store.liveTurns["alpha"])
        assertEquals(true, store.expandedBubbleIds["a_final_2"])
        assertFalse(liveProseBubbleExpandKey("s1:2:1000", "seg_1") in store.expandedBubbleIds)
        composeRule.onNodeWithTag("chat.liveTurn.prose").assertDoesNotExist()
        composeRule.onNodeWithTag("chat.bubble.expandToggle")
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "expanded"))
    }

    @Test
    fun unexpandedStreamingProseHandsOffSeamlesslyToCollapsedPersistedBubble() {
        val store = newStore()
        val userMsg = ChatMessage(id = "u_3", botId = "alpha", sessionId = "s1", turn = 3, role = "user", text = "Summarize")
        store.setBotMessagesDirect("alpha", listOf(userMsg))
        store.liveTurns["alpha"] = LiveTurn(
            turnId = "s1:3:1000",
            sessionId = "s1",
            turn = 3,
            startedAt = 1000L,
            afterMessageId = "u_3",
            segmentSeq = 1L,
            interimKind = "prose",
            interimText = longProseText,
        )

        composeRule.setContent {
            PebbleTheme(dark = true) {
                CompositionLocalProvider(LocalReduceMotion provides true) {
                    val pal = LocalPalette.current.bot("alpha", 0)
                    val listState = rememberLazyListState()
                    val currentMsgs = store.msgs["alpha"].orEmpty()
                    val entries = currentMsgs.map { TimelineEntry.Message(msg = it) }
                    ChatMessageList(
                        store = store,
                        botId = "alpha",
                        bot = store.bots.firstOrNull { it.id == "alpha" },
                        index = 0,
                        botName = "Alpha",
                        pal = pal,
                        inDesktopSidebar = false,
                        compact = true,
                        listState = listState,
                        timelineEntries = entries,
                        botApprovals = emptyList(),
                        botQuestions = emptyList(),
                        sendErr = "",
                        isEmptyMessages = false,
                        onCollabClick = {},
                        onPreviewMedia = {},
                        onDismissKeyboard = {},
                    )
                }
            }
        }

        composeRule.onNodeWithTag("chat.bubble.expandToggle")
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "collapsed"))

        val escapedBody = longProseText.replace("\n", "\\n")
        composeRule.runOnIdle {
            store.handleEvent(
                type = "message",
                p = jsonObj(
                    """{"id":"a_final_3","botId":"alpha","sessionId":"s1","turn":3,"role":"assistant","text":"$escapedBody","durationMs":900}""",
                ),
                url = "",
                tok = "",
                seq = 0,
            )
        }
        composeRule.waitForIdle()

        assertNull(store.liveTurns["alpha"])
        assertFalse(store.expandedBubbleIds["a_final_3"] == true)
        composeRule.onNodeWithTag("chat.liveTurn.prose").assertDoesNotExist()
        composeRule.onNodeWithTag("chat.bubble.expandToggle")
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "collapsed"))
    }

    @Test
    fun botStatusIdleHandoffAndConsumeOncePreventStaleReExpand() {
        val store = newStore()
        val u1 = ChatMessage(id = "u_4", botId = "alpha", sessionId = "s1", turn = 4, role = "user", text = "Run")
        store.setBotMessagesDirect("alpha", listOf(u1))
        val turnId = "s1:4:1000"
        store.liveTurns["alpha"] = LiveTurn(
            turnId = turnId,
            sessionId = "s1",
            turn = 4,
            startedAt = 1000L,
            afterMessageId = "u_4",
            segmentSeq = 1L,
            interimKind = "prose",
            interimText = longProseText,
        )
        store.expandedBubbleIds[liveProseBubbleExpandKey(turnId, "seg_1")] = true

        // 1. Assistant message arrives without isTurnFinal metadata -> consume-once carryover immediately sets a_4 expanded.
        val escapedBody = longProseText.replace("\n", "\\n")
        store.handleEvent(
            type = "message",
            p = jsonObj(
                """{"id":"a_4","botId":"alpha","sessionId":"s1","turn":4,"role":"assistant","text":"$escapedBody"}""",
            ),
            url = "",
            tok = "",
            seq = 0,
        )
        assertEquals(true, store.expandedBubbleIds["a_4"])
        assertFalse(liveProseBubbleExpandKey(turnId, "seg_1") in store.expandedBubbleIds)

        // User collapses a_4 before bot_status(busy=false) arrives.
        store.expandedBubbleIds.remove("a_4")

        // 2. bot_status(busy=false) arrives -> clears liveTurn and must NOT re-expand a_4.
        store.handleEvent(
            type = "bot_status",
            p = jsonObj("""{"id":"alpha","name":"Alpha","busy":false}"""),
            url = "",
            tok = "",
            seq = 0,
        )
        assertNull(store.liveTurns["alpha"])
        assertFalse(store.expandedBubbleIds["a_4"] == true)
    }

    @Test
    fun botStatusIdleBeforeMessageSseCarriesOverDuringHandoffGrace() {
        val store = newStore()
        val u5 = ChatMessage(id = "u_5", botId = "alpha", sessionId = "s1", turn = 5, role = "user", text = "Run")
        store.setBotMessagesDirect("alpha", listOf(u5))
        val turnId = "s1:5:1000"
        store.liveTurns["alpha"] = LiveTurn(
            turnId = turnId,
            sessionId = "s1",
            turn = 5,
            startedAt = 1000L,
            afterMessageId = "u_5",
            segmentSeq = 1L,
            interimKind = "prose",
            interimText = longProseText,
        )
        store.expandedBubbleIds[liveProseBubbleExpandKey(turnId, "seg_1")] = true

        // 1. bot_status(busy=false) arrives before message SSE -> enters delayed handoff grace.
        store.handleEvent(
            type = "bot_status",
            p = jsonObj("""{"id":"alpha","name":"Alpha","busy":false}"""),
            url = "",
            tok = "",
            seq = 0,
        )
        assertEquals(turnId, store.liveTurns["alpha"]?.turnId)

        // 2. message SSE arrives during grace window (even without durationMs/costUsd) -> clears liveTurn and carries over.
        val escapedBody = longProseText.replace("\n", "\\n")
        store.handleEvent(
            type = "message",
            p = jsonObj(
                """{"id":"a_5","botId":"alpha","sessionId":"s1","turn":5,"role":"assistant","text":"$escapedBody"}""",
            ),
            url = "",
            tok = "",
            seq = 0,
        )
        assertNull(store.liveTurns["alpha"])
        assertEquals(true, store.expandedBubbleIds["a_5"])
        assertFalse(liveProseBubbleExpandKey(turnId, "seg_1") in store.expandedBubbleIds)
    }
}
