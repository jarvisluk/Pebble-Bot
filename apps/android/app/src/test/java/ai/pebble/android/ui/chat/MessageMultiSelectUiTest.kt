package ai.pebble.android.ui.chat

import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.MAX_MULTI_SELECT_MESSAGES
import ai.pebble.android.data.MessageForwardedFrom
import ai.pebble.android.data.MessageSendStatus
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.formatSelectedMessagesForCopy
import ai.pebble.android.data.toggleMultiSelectItem
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleTheme
import android.content.Context
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsOff
import androidx.compose.ui.test.assertIsOn
import androidx.compose.ui.test.click
import androidx.compose.ui.test.getUnclippedBoundsInRoot
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.height
import androidx.compose.ui.unit.width
import androidx.test.core.app.ApplicationProvider
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import kotlin.math.abs

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34], qualifiers = "w411dp-h915dp-xxhdpi")
class MessageMultiSelectUiTest {

    @get:Rule
    val composeRule = createComposeRule()

    private fun newStore(lang: String = "en"): PebbleStore {
        val ctx = ApplicationProvider.getApplicationContext<Context>()
        return PebbleStore(ctx).apply {
            updateLangPref(lang)
            bots = listOf(
                BotStatus(id = "alpha", name = "Alpha"),
                BotStatus(id = "beta", name = "Beta"),
            )
        }
    }

    @Test
    fun multiSelectSupportsUserAndBotFullRowTapsDeselectAndNonSelectableGuards() {
        val store = newStore("en")
        val userMsg = ChatMessage(
            id = "msg_user_1",
            botId = "alpha",
            role = "user",
            text = "My own user message",
            clientMsgId = "cmsg_client_1",
            createdAt = "2026-12-31T08:00:00Z",
        )
        val botMsg = ChatMessage(
            id = "msg_bot_1",
            botId = "alpha",
            role = "assistant",
            text = "Bot reply content",
            createdAt = "2026-12-31T08:00:05Z",
        )
        val longUserMsg = ChatMessage(
            id = "msg_user_long_1",
            botId = "alpha",
            role = "user",
            text = (1..16).joinToString("\n") { "Long user line $it for collapsible multi-select check" },
            clientMsgId = "cmsg_client_long_1",
            createdAt = "2026-12-31T08:00:10Z",
        )
        val sendingMsg = ChatMessage(
            id = "local_cmsg_sending",
            botId = "alpha",
            role = "user",
            text = "Still sending",
            clientMsgId = "cmsg_sending",
            sendStatus = MessageSendStatus.SENDING,
            createdAt = "2026-12-31T08:00:15Z",
        )
        val mergedFwdMsg = ChatMessage(
            id = "msg_merged_1",
            botId = "alpha",
            role = "user",
            text = "Merged forward summary",
            forwardedFrom = MessageForwardedFrom(
                botId = "beta",
                botName = "Beta",
                messageId = "src_1",
                merged = true,
            ),
            createdAt = "2026-12-31T08:00:20Z",
        )

        // Verify TimelineEntry.Message uses clientMsgId for LazyColumn key while multi-select uses durable msg.id.
        val userEntry = TimelineEntry.Message(userMsg)
        assertEquals("cmsg_client_1", userEntry.id)
        assertTrue(userMsg.isForwardable)
        assertTrue(botMsg.isForwardable)
        assertTrue(longUserMsg.isForwardable)
        assertFalse(sendingMsg.isForwardable)
        assertFalse(mergedFwdMsg.isForwardable)

        val messages = listOf(userMsg, botMsg, longUserMsg, sendingMsg, mergedFwdMsg)
        var selectedIds by mutableStateOf(emptySet<String>())
        var longExpanded by mutableStateOf(false)
        var copiedText = ""
        var forwardedIds: List<String> = emptyList()

        composeRule.setContent {
            PebbleTheme(dark = true) {
                val p = LocalPalette.current
                val pal = p.bot("alpha", 0)
                val chronological = messages.filter { it.id in selectedIds && it.isForwardable }
                Column(
                    modifier = Modifier.width(380.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    for (m in messages) {
                        MessageBubble(
                            store = store,
                            msg = m,
                            soft = pal.bubbleBg,
                            bubbleText = pal.bubbleText,
                            onPreviewMedia = {},
                            botId = "alpha",
                            botName = "Alpha",
                            accentColor = pal.collabInk,
                            checkAccentColor = pal.accent,
                            checkOnAccentColor = pal.onAccent,
                            compact = true,
                            multiSelectMode = true,
                            isSelected = m.id in selectedIds,
                            onToggleSelect = { target ->
                                val (next, _) = toggleMultiSelectItem(selectedIds, target.id, MAX_MULTI_SELECT_MESSAGES)
                                selectedIds = next
                            },
                            isBodyExpanded = if (m.id == longUserMsg.id) longExpanded else null,
                            onToggleBodyExpanded = if (m.id == longUserMsg.id) ({ longExpanded = !longExpanded }) else null,
                        )
                    }
                    ChatMultiSelectActionBar(
                        store = store,
                        selectedCount = chronological.size,
                        canForward = true,
                        accentColor = pal.accent,
                        accentTextColor = pal.onAccent,
                        compact = true,
                        inDesktopSidebar = false,
                        onCancel = { selectedIds = emptySet() },
                        onCopy = {
                            copiedText = formatSelectedMessagesForCopy(chronological, botName = "Alpha", youLabel = "You")
                        },
                        onForward = {
                            forwardedIds = chronological.map { it.id }
                        },
                    )
                }
            }
        }

        // Selectable rows render; non-selectable sending and merged-forward rows do not.
        composeRule.onNodeWithTag("chat.select.row.${userMsg.id}").assertIsDisplayed().assertIsOff()
        composeRule.onNodeWithTag("chat.select.row.${botMsg.id}").assertIsDisplayed().assertIsOff()
        composeRule.onNodeWithTag("chat.select.row.${longUserMsg.id}").assertIsDisplayed().assertIsOff()
        composeRule.onAllNodesWithTag("chat.select.row.${sendingMsg.id}").assertCountEquals(0)
        composeRule.onAllNodesWithTag("chat.select.row.${mergedFwdMsg.id}").assertCountEquals(0)

        // Layout parity: both user and bot checkboxes align on the same leading X coordinate,
        // have consistent 22dp size, and both selectable rows span the full container width & >= 48dp height.
        val userCheckBounds = composeRule.onNodeWithTag("chat.select.check.${userMsg.id}").getUnclippedBoundsInRoot()
        val botCheckBounds = composeRule.onNodeWithTag("chat.select.check.${botMsg.id}").getUnclippedBoundsInRoot()
        assertTrue(
            "User and bot checkboxes must align on the same leading X (${userCheckBounds.left} vs ${botCheckBounds.left})",
            abs((userCheckBounds.left - botCheckBounds.left).value) <= 1f,
        )
        assertTrue("Checkbox width must be ~22dp, got ${userCheckBounds.width}", abs(userCheckBounds.width.value - 22f) <= 1f)
        assertTrue("Checkbox height must be ~22dp, got ${userCheckBounds.height}", abs(userCheckBounds.height.value - 22f) <= 1f)

        val userRowBounds = composeRule.onNodeWithTag("chat.select.row.${userMsg.id}").getUnclippedBoundsInRoot()
        val botRowBounds = composeRule.onNodeWithTag("chat.select.row.${botMsg.id}").getUnclippedBoundsInRoot()
        assertTrue("User multi-select row must span full width, got ${userRowBounds.width}", userRowBounds.width >= 375.dp)
        assertTrue("User multi-select row must be >= 48dp tall, got ${userRowBounds.height}", userRowBounds.height >= 48.dp)
        assertTrue("Bot multi-select row must span full width, got ${botRowBounds.width}", botRowBounds.width >= 375.dp)

        // 1. Tap the blank left region of the right-aligned user row -> selects user message.
        composeRule.onNodeWithTag("chat.select.row.${userMsg.id}").performTouchInput {
            click(Offset(width * 0.25f, height * 0.5f))
        }
        composeRule.waitForIdle()
        assertEquals(setOf(userMsg.id), selectedIds)
        composeRule.onNodeWithTag("chat.select.row.${userMsg.id}").assertIsOn()

        // 2. Tap directly on the user bubble text (previously intercepted by SelectionContainer) -> deselects user message.
        composeRule.onNodeWithText("My own user message").performClick()
        composeRule.waitForIdle()
        assertEquals(emptySet<String>(), selectedIds)
        composeRule.onNodeWithTag("chat.select.row.${userMsg.id}").assertIsOff()

        // 3. Re-select user message by tapping right side of row, then select bot message by tapping blank right area.
        composeRule.onNodeWithTag("chat.select.row.${userMsg.id}").performTouchInput {
            click(Offset(width * 0.85f, height * 0.5f))
        }
        composeRule.onNodeWithTag("chat.select.row.${botMsg.id}").performTouchInput {
            click(Offset(width * 0.85f, height * 0.5f))
        }
        composeRule.waitForIdle()
        assertEquals(setOf(userMsg.id, botMsg.id), selectedIds)
        composeRule.onNodeWithTag("chat.select.row.${userMsg.id}").assertIsOn()
        composeRule.onNodeWithTag("chat.select.row.${botMsg.id}").assertIsOn()

        // 4. Tapping the long collapsible user message selects it WITHOUT expanding the bubble.
        composeRule.onNodeWithTag("chat.select.row.${longUserMsg.id}").performClick()
        composeRule.waitForIdle()
        assertTrue(longUserMsg.id in selectedIds)
        assertFalse("Long collapsible user bubble must not expand on multi-select tap", longExpanded)

        // 5. Deselect bot message by tapping directly on bot text, leaving user messages selected.
        composeRule.onNodeWithText("Bot reply content").performClick()
        composeRule.waitForIdle()
        assertEquals(setOf(userMsg.id, longUserMsg.id), selectedIds)
        composeRule.onNodeWithTag("chat.select.row.${botMsg.id}").assertIsOff()

        // 6. Re-select bot message and verify batch Copy & Forward receive user + bot in chronological order.
        composeRule.onNodeWithTag("chat.select.row.${botMsg.id}").performClick()
        composeRule.waitForIdle()
        composeRule.onNodeWithTag("chat.multiselect.copy").performClick()
        composeRule.onNodeWithTag("chat.multiselect.forward").performClick()
        composeRule.waitForIdle()

        assertTrue(copiedText.contains("You: My own user message"))
        assertTrue(copiedText.contains("Alpha: Bot reply content"))
        assertEquals(listOf(userMsg.id, botMsg.id, longUserMsg.id), forwardedIds)
    }
}
