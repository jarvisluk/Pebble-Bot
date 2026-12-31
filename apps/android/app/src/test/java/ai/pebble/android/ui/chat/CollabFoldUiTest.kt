package ai.pebble.android.ui.chat

import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.ui.theme.PebbleTheme
import android.content.Context
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.core.app.ApplicationProvider
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34], qualifiers = "w411dp-h915dp-xxhdpi")
class CollabFoldUiTest {

    @get:Rule
    val composeRule = createComposeRule()

    private fun newStore(lang: String = "en"): PebbleStore {
        val ctx = ApplicationProvider.getApplicationContext<Context>()
        return PebbleStore(ctx).apply {
            updateLangPref(lang)
            bots = listOf(
                BotStatus(id = "forge", name = "Forge"),
                BotStatus(id = "prism", name = "Prism"),
            )
        }
    }

    @Test
    fun singleTurnCollabFoldExpandsInPlaceWithoutRailsOrDuplicateSummaryHeader() {
        val store = newStore("en")
        val msg = ChatMessage(
            id = "cb_1",
            role = "bot_out",
            from = "bot:forge",
            to = "bot:prism",
            text = "Accepted Option A and launched five isolated worktrees.",
            createdAt = "2026-12-31T09:18:00Z",
            durationMs = 153_000.0,
            costUsd = 0.4353,
        )
        val entry = TimelineEntry.Collab(
            id = "collab_cb_1",
            peerId = "prism",
            items = listOf(msg),
            createdAt = msg.createdAt,
        )
        var expanded by mutableStateOf(false)

        composeRule.setContent {
            PebbleTheme(dark = true) {
                CollabFoldRow(
                    store = store,
                    botId = "forge",
                    botName = "Forge",
                    entry = entry,
                    isLastGroupForPeer = true,
                    expanded = expanded,
                    onToggleExpand = { expanded = !expanded },
                    onPreviewMedia = {},
                )
            }
        }

        // Collapsed state shows single-line capsule with summary and no expanded container.
        composeRule.onNodeWithTag("collab.fold.row").assertIsDisplayed()
        composeRule.onNodeWithText("Forge ↔ Prism · Accepted Option A", substring = true).assertIsDisplayed()
        composeRule.onAllNodesWithTag("collab.fold.expandedContainer").assertCountEquals(0)
        composeRule.onAllNodesWithTag("collab.entry.flatBody").assertCountEquals(0)

        // Tap capsule -> expands in-place into unified light container.
        composeRule.onNodeWithTag("collab.fold.row").performClick()
        composeRule.waitForIdle()
        assertTrue(expanded)

        composeRule.onNodeWithTag("collab.fold.expandedContainer").assertIsDisplayed()
        composeRule.onNodeWithText("Forge ↔ Prism").assertIsDisplayed()
        composeRule.onNodeWithText(store.t("collabCount", mapOf("count" to 1))).assertIsDisplayed()
        composeRule.onNodeWithText(store.t("collabStatusCompleted")).assertIsDisplayed()
        // Summary is no longer repeated in the header alongside participants.
        composeRule.onAllNodesWithTag("collab.entry.rail").assertCountEquals(0)
        composeRule.onAllNodesWithTag("collab.entry.flatBody").assertCountEquals(1)
        composeRule.onAllNodesWithTag("collab.fold.itemDivider").assertCountEquals(0)
        composeRule.onNodeWithText("Accepted Option A and launched five isolated worktrees.", substring = true).assertIsDisplayed()

        // Tap expanded header -> collapses back to single-line pill.
        composeRule.onNodeWithTag("collab.fold.row").performClick()
        composeRule.waitForIdle()
        assertFalse(expanded)
        composeRule.onAllNodesWithTag("collab.fold.expandedContainer").assertCountEquals(0)
        composeRule.onNodeWithText("Forge ↔ Prism · Accepted Option A", substring = true).assertIsDisplayed()
    }

    @Test
    fun multiTurnExpandedCollabRendersHorizontalDividersAndLongBodyExpandToggle() {
        val store = newStore("zh-CN")
        val longReply = (1..9).joinToString("\n") { "Line $it: detailed cross-bot handoff notes across modules." }
        val m1 = ChatMessage(
            id = "cb_m1",
            role = "bot_in",
            from = "bot:prism",
            to = "bot:forge",
            text = "Confirmed Option A, proceed with five worktrees.",
            createdAt = "2026-12-31T09:15:00Z",
        )
        val m2 = ChatMessage(
            id = "cb_m2",
            role = "bot_out",
            from = "bot:forge",
            to = "bot:prism",
            text = longReply,
            createdAt = "2026-12-31T09:18:00Z",
            durationMs = 153_000.0,
            costUsd = 0.4353,
        )
        val entry = TimelineEntry.Collab(
            id = "collab_cb_m1",
            peerId = "prism",
            items = listOf(m1, m2),
            createdAt = m1.createdAt,
        )
        var expanded by mutableStateOf(true)

        composeRule.setContent {
            PebbleTheme(dark = false) {
                CollabFoldRow(
                    store = store,
                    botId = "forge",
                    botName = "Forge",
                    entry = entry,
                    isLastGroupForPeer = true,
                    expanded = expanded,
                    onToggleExpand = { expanded = !expanded },
                    onPreviewMedia = {},
                )
            }
        }

        composeRule.onNodeWithTag("collab.fold.expandedContainer").assertIsDisplayed()
        composeRule.onNodeWithText("Prism ↔ Forge").assertIsDisplayed()
        composeRule.onNodeWithText(store.t("collabCount", mapOf("count" to 2))).assertIsDisplayed()
        composeRule.onAllNodesWithTag("collab.entry.rail").assertCountEquals(0)
        composeRule.onAllNodesWithTag("collab.entry.flatBody").assertCountEquals(2)
        // Exactly 1 horizontal divider between 2 turns.
        composeRule.onAllNodesWithTag("collab.fold.itemDivider").assertCountEquals(1)
        assertEquals(2, entry.items.size)

        // Long body preserves expand/collapse full text button inside flat expanded layout.
        composeRule.onNodeWithTag("collab.entry.expandToggle").assertIsDisplayed()
        composeRule.onNodeWithText(store.t("collabShowMore")).assertIsDisplayed()
        composeRule.onNodeWithTag("collab.entry.expandToggle").performClick()
        composeRule.waitForIdle()
        composeRule.onNodeWithText(store.t("collabShowLess")).assertIsDisplayed()
    }
}
