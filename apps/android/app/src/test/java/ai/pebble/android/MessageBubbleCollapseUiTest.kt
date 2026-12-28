package ai.pebble.android

import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.MessageMedia
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.ui.chat.ChatMessageList
import ai.pebble.android.ui.chat.CollabSheetView
import ai.pebble.android.ui.chat.MessageBubble
import ai.pebble.android.ui.chat.TimelineEntry
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleTheme
import android.content.Context
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.UriHandler
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assert
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.click
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.longClick
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.test.performTouchInput
import androidx.test.core.app.ApplicationProvider
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34], qualifiers = "w411dp-h915dp-xxhdpi")
class MessageBubbleCollapseUiTest {

    @get:Rule
    val composeRule = createComposeRule()

    private fun newStore(): PebbleStore {
        val ctx = ApplicationProvider.getApplicationContext<Context>()
        return PebbleStore(ctx).apply {
            updateLangPref("en")
        }
    }

    private fun makeAssistantMessage(id: String, text: String): ChatMessage = ChatMessage(
        id = id,
        botId = "alpha",
        sessionId = "ses-1",
        turn = 1,
        role = "assistant",
        text = text,
        createdAt = "2026-12-25T10:15:00Z",
    )

    private fun makeUserMessage(
        id: String,
        text: String,
        media: List<MessageMedia>? = null,
        clientMsgId: String? = null,
    ): ChatMessage = ChatMessage(
        id = id,
        botId = "alpha",
        sessionId = "ses-1",
        turn = 1,
        role = "user",
        text = text,
        media = media,
        createdAt = "2026-12-28T10:15:00Z",
        clientMsgId = clientMsgId,
    )

    private val longPlainText: String =
        (1..16).joinToString("\n") { "Paragraph line $it with enough detail to exceed fold height cleanly." }

    @Test
    fun shortAssistantMessageDoesNotRenderFoldControls() {
        val store = newStore()
        composeRule.setContent {
            PebbleTheme(dark = true) {
                MessageBubble(
                    store = store,
                    msg = makeAssistantMessage("short-1", "Short reply."),
                    soft = LocalPalette.current.s1,
                    onPreviewMedia = {},
                    botId = "alpha",
                    botName = "Alpha",
                )
            }
        }

        composeRule.onNodeWithTag("chat.bubble.foldBody").assertDoesNotExist()
        composeRule.onNodeWithTag("chat.bubble.expandToggle").assertDoesNotExist()
    }

    @Test
    fun tappingBubbleBodyTogglesCollapsedAndExpandedAndButtonDoesNotDoubleToggle() {
        val store = newStore()
        var expanded by mutableStateOf(false)
        var toggleCount = 0

        composeRule.setContent {
            PebbleTheme(dark = true) {
                MessageBubble(
                    store = store,
                    msg = makeAssistantMessage("long-1", longPlainText),
                    soft = LocalPalette.current.s1,
                    onPreviewMedia = {},
                    botId = "alpha",
                    botName = "Alpha",
                    onReply = { _, _ -> },
                    isBodyExpanded = expanded,
                    onToggleBodyExpanded = {
                        toggleCount += 1
                        expanded = !expanded
                    },
                )
            }
        }

        composeRule.onNodeWithTag("chat.bubble.expandToggle")
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "collapsed"))

        // Tap body in collapsed state -> expands once.
        composeRule.onNodeWithTag("chat.bubble.foldBody", useUnmergedTree = true).performTouchInput { click() }
        composeRule.waitForIdle()
        assertEquals(1, toggleCount)
        assertEquals(true, expanded)
        composeRule.onNodeWithTag("chat.bubble.expandToggle")
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "expanded"))

        // Tap body in expanded state -> collapses once.
        composeRule.onNodeWithTag("chat.bubble.foldBody", useUnmergedTree = true).performTouchInput { click() }
        composeRule.waitForIdle()
        assertEquals(2, toggleCount)
        assertEquals(false, expanded)
        composeRule.onNodeWithTag("chat.bubble.expandToggle")
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "collapsed"))

        // Tap explicit expand button -> toggles once (not twice).
        composeRule.onNodeWithTag("chat.bubble.expandToggle").performClick()
        composeRule.waitForIdle()
        assertEquals(3, toggleCount)
        assertEquals(true, expanded)

        // Tap explicit collapse button -> toggles once (not twice).
        composeRule.onNodeWithTag("chat.bubble.expandToggle").performClick()
        composeRule.waitForIdle()
        assertEquals(4, toggleCount)
        assertEquals(false, expanded)
    }

    @Test
    fun clickingCodeCopyButtonDoesNotToggleCollapsibleBubble() {
        val store = newStore()
        var expanded by mutableStateOf(true)
        var toggleCount = 0
        val longWithCode = buildString {
            appendLine("```kotlin")
            appendLine("val sample = 42")
            appendLine("```")
            appendLine()
            append(longPlainText)
        }

        composeRule.setContent {
            PebbleTheme(dark = true) {
                MessageBubble(
                    store = store,
                    msg = makeAssistantMessage("code-1", longWithCode),
                    soft = LocalPalette.current.s1,
                    onPreviewMedia = {},
                    botId = "alpha",
                    botName = "Alpha",
                    isBodyExpanded = expanded,
                    onToggleBodyExpanded = {
                        toggleCount += 1
                        expanded = !expanded
                    },
                )
            }
        }

        composeRule.onNodeWithText("Copy").performClick()
        composeRule.waitForIdle()
        assertEquals("Copy button click must not toggle bubble fold", 0, toggleCount)
        assertEquals(true, expanded)
    }

    @Test
    fun clickingMarkdownLinkOpensUriWithoutTogglingBubble() {
        val store = newStore()
        var expanded by mutableStateOf(true)
        var toggleCount = 0
        val openedUris = mutableListOf<String>()
        val fakeUriHandler = object : UriHandler {
            override fun openUri(uri: String) {
                openedUris.add(uri)
            }
        }
        val longWithLink = buildString {
            appendLine("[OpenPebbleDocs](https://pebble.dev/docs)")
            appendLine()
            append(longPlainText)
        }

        composeRule.setContent {
            PebbleTheme(dark = true) {
                CompositionLocalProvider(LocalUriHandler provides fakeUriHandler) {
                    MessageBubble(
                        store = store,
                        msg = makeAssistantMessage("link-1", longWithLink),
                        soft = LocalPalette.current.s1,
                        onPreviewMedia = {},
                        botId = "alpha",
                        botName = "Alpha",
                        isBodyExpanded = expanded,
                        onToggleBodyExpanded = {
                            toggleCount += 1
                            expanded = !expanded
                        },
                    )
                }
            }
        }

        // Tap directly near the start of the link line so LinkAnnotation handles the click.
        composeRule.onNodeWithText("OpenPebbleDocs").performTouchInput {
            click(Offset(16f, centerY))
        }
        composeRule.waitForIdle()
        assertEquals(listOf("https://pebble.dev/docs"), openedUris)
        assertEquals("Link click must not toggle bubble fold", 0, toggleCount)
        assertEquals(true, expanded)
    }

    @Test
    fun longPressOpensActionMenuWithoutTogglingAndSelectionContainerStillTogglesOnTap() {
        val store = newStore()
        var expanded by mutableStateOf(false)
        var toggleCount = 0

        composeRule.setContent {
            PebbleTheme(dark = true) {
                MessageBubble(
                    store = store,
                    msg = makeAssistantMessage("longpress-1", longPlainText),
                    soft = LocalPalette.current.s1,
                    onPreviewMedia = {},
                    botId = "alpha",
                    botName = "Alpha",
                    onReply = { _, _ -> },
                    onSelectText = {},
                    isBodyExpanded = expanded,
                    onToggleBodyExpanded = {
                        toggleCount += 1
                        expanded = !expanded
                    },
                )
            }
        }

        composeRule.onNodeWithTag("chat.bubble.foldBody", useUnmergedTree = true).performTouchInput {
            longClick()
        }
        composeRule.waitForIdle()
        assertEquals("Long press must not toggle bubble fold", 0, toggleCount)
        assertEquals(false, expanded)
        composeRule.onNodeWithText(store.t("msgReply")).assertIsDisplayed()
    }

    @Test
    fun clickingMarkdownLinkWithActionMenuOpensUriWithoutTogglingBubble() {
        val store = newStore()
        var expanded by mutableStateOf(true)
        var toggleCount = 0
        val openedUris = mutableListOf<String>()
        val fakeUriHandler = object : UriHandler {
            override fun openUri(uri: String) {
                openedUris.add(uri)
            }
        }
        val longWithLink = buildString {
            appendLine("[OpenPebbleDocs](https://pebble.dev/docs)")
            appendLine()
            append(longPlainText)
        }

        composeRule.setContent {
            PebbleTheme(dark = true) {
                CompositionLocalProvider(LocalUriHandler provides fakeUriHandler) {
                    MessageBubble(
                        store = store,
                        msg = makeAssistantMessage("link-menu-1", longWithLink),
                        soft = LocalPalette.current.s1,
                        onPreviewMedia = {},
                        botId = "alpha",
                        botName = "Alpha",
                        onReply = { _, _ -> },
                        onSelectText = {},
                        isBodyExpanded = expanded,
                        onToggleBodyExpanded = {
                            toggleCount += 1
                            expanded = !expanded
                        },
                    )
                }
            }
        }

        composeRule.onNodeWithText("OpenPebbleDocs", useUnmergedTree = true).performTouchInput {
            click(Offset(16f, centerY))
        }
        composeRule.waitForIdle()
        assertEquals(listOf("https://pebble.dev/docs"), openedUris)
        assertEquals("Link click must not toggle bubble fold even with action menu", 0, toggleCount)
        assertEquals(true, expanded)
    }

    @Test
    fun collapsibleBodyWorksInsideSelectionContainerWhenNoActionMenu() {
        val store = newStore()
        var expanded by mutableStateOf(false)
        var toggleCount = 0

        composeRule.setContent {
            PebbleTheme(dark = true) {
                MessageBubble(
                    store = store,
                    msg = makeAssistantMessage("selectable-1", longPlainText),
                    soft = LocalPalette.current.s1,
                    onPreviewMedia = {},
                    botId = "alpha",
                    botName = "Alpha",
                    isBodyExpanded = expanded,
                    onToggleBodyExpanded = {
                        toggleCount += 1
                        expanded = !expanded
                    },
                )
            }
        }

        composeRule.onNodeWithTag("chat.bubble.foldBody").performTouchInput { click() }
        composeRule.waitForIdle()
        assertEquals(1, toggleCount)
        assertEquals(true, expanded)
    }

    @Test
    fun collabSheetLongEntryBodyTapTogglesExpandedAndButtonDoesNotDoubleToggle() {
        val store = newStore()
        val longCollabBody = (1..10).joinToString("\n") { "Collab line $it: synchronized analysis across peer bots." }
        store.msgs["alpha"] = listOf(
            ChatMessage(
                id = "collab-long-1",
                botId = "alpha",
                sessionId = "ses-1",
                turn = 1,
                role = "bot_out",
                from = "bot:alpha",
                to = "bot:beta",
                text = longCollabBody,
                createdAt = "2026-12-26T10:15:00Z",
            ),
        )

        composeRule.setContent {
            PebbleTheme(dark = true) {
                CollabSheetView(store = store, botId = "alpha", peerId = "beta", onClose = {})
            }
        }

        composeRule.onNodeWithText(store.t("collabShowMore")).assertIsDisplayed()

        // Tap collapsed collab body -> expands once.
        composeRule.onNodeWithTag("collab.entry.foldBody", useUnmergedTree = true).performTouchInput { click() }
        composeRule.waitForIdle()
        composeRule.onNodeWithText(store.t("collabShowLess")).assertIsDisplayed()

        // Tap expanded collab body -> collapses back.
        composeRule.onNodeWithTag("collab.entry.foldBody", useUnmergedTree = true).performTouchInput { click() }
        composeRule.waitForIdle()
        composeRule.onNodeWithText(store.t("collabShowMore")).assertIsDisplayed()

        // Tap explicit Show more button -> expands once without double-toggling.
        composeRule.onNodeWithTag("collab.entry.expandToggle").performClick()
        composeRule.waitForIdle()
        composeRule.onNodeWithText(store.t("collabShowLess")).assertIsDisplayed()
    }

    @Test
    fun expandedBubblePersistsAcrossSecondaryPageRoundTripAndTogglesAfterFormFocus() {
        val store = newStore()
        val msg = makeAssistantMessage("persist-long-1", longPlainText)
        val entries = listOf(
            TimelineEntry.Message(
                msg = msg,
                showStamp = false,
                stampText = "",
                switchedSide = false,
            ),
        )
        var showSecondaryPage by mutableStateOf(false)
        var formValue by mutableStateOf("")

        composeRule.setContent {
            PebbleTheme(dark = true) {
                val pal = LocalPalette.current.bot("alpha", 0)
                if (showSecondaryPage) {
                    Column(modifier = Modifier.fillMaxSize()) {
                        Text("Secondary Page")
                        OutlinedTextField(
                            value = formValue,
                            onValueChange = { formValue = it },
                            modifier = Modifier.testTag("secondary.form.input"),
                        )
                    }
                } else {
                    Column(modifier = Modifier.fillMaxSize()) {
                        OutlinedTextField(
                            value = formValue,
                            onValueChange = { formValue = it },
                            modifier = Modifier.testTag("chat.inline.form.input"),
                        )
                        val listState = rememberLazyListState()
                        ChatMessageList(
                            store = store,
                            botId = "alpha",
                            bot = null,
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
        }

        // Focus inline form input, then expand the collapsed message bubble.
        composeRule.onNodeWithTag("chat.inline.form.input").performClick()
        composeRule.onNodeWithTag("chat.inline.form.input").performTextInput("hello")
        composeRule.waitForIdle()

        composeRule.onNodeWithTag("chat.bubble.expandToggle")
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "collapsed"))
            .performClick()
        composeRule.waitForIdle()
        composeRule.onNodeWithTag("chat.bubble.expandToggle")
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "expanded"))
        assertEquals(true, store.expandedBubbleIds["persist-long-1"])

        // Leave to a secondary page (unmounting ChatMessageList), interact with its form, then return.
        showSecondaryPage = true
        composeRule.waitForIdle()
        composeRule.onNodeWithTag("secondary.form.input").performClick()
        composeRule.waitForIdle()

        showSecondaryPage = false
        composeRule.waitForIdle()

        // Expanded state must survive secondary-page round-trip and toggle cleanly afterwards.
        composeRule.onNodeWithTag("chat.bubble.expandToggle")
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "expanded"))
            .performClick()
        composeRule.waitForIdle()
        composeRule.onNodeWithTag("chat.bubble.expandToggle")
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "collapsed"))

        composeRule.onNodeWithTag("chat.bubble.expandToggle").performClick()
        composeRule.waitForIdle()
        composeRule.onNodeWithTag("chat.bubble.expandToggle")
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "expanded"))
    }

    @Test
    fun shortUserMessageDoesNotRenderFoldControls() {
        val store = newStore()
        composeRule.setContent {
            PebbleTheme(dark = false) {
                val pal = LocalPalette.current.bot("alpha", 0)
                MessageBubble(
                    store = store,
                    msg = makeUserMessage("user-short-1", "Short question."),
                    soft = pal.bubbleBg,
                    bubbleText = pal.bubbleText,
                    onPreviewMedia = {},
                    botId = "alpha",
                    botName = "Alpha",
                )
            }
        }

        composeRule.onNodeWithTag("chat.bubble.foldBody").assertDoesNotExist()
        composeRule.onNodeWithTag("chat.bubble.expandToggle").assertDoesNotExist()
    }

    @Test
    fun longUserMessageTogglesOnBodyTapAndButtonInDarkBotTheme() {
        val store = newStore()
        var expanded by mutableStateOf(false)
        var toggleCount = 0

        composeRule.setContent {
            PebbleTheme(dark = true) {
                val pal = LocalPalette.current.bot("alpha", 4, "#5b8bb5")
                MessageBubble(
                    store = store,
                    msg = makeUserMessage("user-long-1", longPlainText),
                    soft = pal.bubbleBg,
                    bubbleText = pal.bubbleText,
                    onPreviewMedia = {},
                    botId = "alpha",
                    botName = "Alpha",
                    onReply = { _, _ -> },
                    isBodyExpanded = expanded,
                    onToggleBodyExpanded = {
                        toggleCount += 1
                        expanded = !expanded
                    },
                )
            }
        }

        composeRule.onNodeWithTag("chat.bubble.expandToggle")
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "collapsed"))

        // Tap body in collapsed state -> expands once.
        composeRule.onNodeWithTag("chat.bubble.foldBody", useUnmergedTree = true).performTouchInput { click() }
        composeRule.waitForIdle()
        assertEquals(1, toggleCount)
        assertEquals(true, expanded)
        composeRule.onNodeWithTag("chat.bubble.expandToggle")
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "expanded"))

        // Tap body in expanded state -> collapses once.
        composeRule.onNodeWithTag("chat.bubble.foldBody", useUnmergedTree = true).performTouchInput { click() }
        composeRule.waitForIdle()
        assertEquals(2, toggleCount)
        assertEquals(false, expanded)

        // Explicit button toggles once (never double-toggles).
        composeRule.onNodeWithTag("chat.bubble.expandToggle").performClick()
        composeRule.waitForIdle()
        assertEquals(3, toggleCount)
        assertEquals(true, expanded)
    }

    @Test
    fun longUserMessageLongPressOpensActionMenuWithoutToggling() {
        val store = newStore()
        var expanded by mutableStateOf(false)
        var toggleCount = 0

        composeRule.setContent {
            PebbleTheme(dark = false) {
                val pal = LocalPalette.current.bot("alpha", 0, "#d9774b")
                MessageBubble(
                    store = store,
                    msg = makeUserMessage("user-longpress-1", longPlainText),
                    soft = pal.bubbleBg,
                    bubbleText = pal.bubbleText,
                    onPreviewMedia = {},
                    botId = "alpha",
                    botName = "Alpha",
                    onReply = { _, _ -> },
                    onSelectText = {},
                    isBodyExpanded = expanded,
                    onToggleBodyExpanded = {
                        toggleCount += 1
                        expanded = !expanded
                    },
                )
            }
        }

        composeRule.onNodeWithTag("chat.bubble.foldBody", useUnmergedTree = true).performTouchInput {
            longClick()
        }
        composeRule.waitForIdle()
        assertEquals("Long press on user bubble must not toggle fold", 0, toggleCount)
        assertEquals(false, expanded)
        composeRule.onNodeWithText(store.t("msgReply")).assertIsDisplayed()
    }

    @Test
    fun longUserMessageWithInlineImageLinkOpensPreviewWithoutTogglingFold() {
        val store = newStore()
        var expanded by mutableStateOf(true)
        var toggleCount = 0
        val previewed = mutableListOf<String>()
        val img = MessageMedia(
            id = "img-1",
            kind = "image",
            name = "screen.png",
            mimeType = "image/png",
            url = "/api/media/img-1",
        )
        val longWithImageRef = "[Image #1]\n\n$longPlainText"

        composeRule.setContent {
            PebbleTheme(dark = true) {
                val pal = LocalPalette.current.bot("alpha", 3, "#7aaa98")
                MessageBubble(
                    store = store,
                    msg = makeUserMessage("user-img-1", longWithImageRef, media = listOf(img)),
                    soft = pal.bubbleBg,
                    bubbleText = pal.bubbleText,
                    onPreviewMedia = { previewed.add(it.id) },
                    botId = "alpha",
                    botName = "Alpha",
                    onReply = { _, _ -> },
                    isBodyExpanded = expanded,
                    onToggleBodyExpanded = {
                        toggleCount += 1
                        expanded = !expanded
                    },
                )
            }
        }

        val refLabel = store.t("inlineImageRef", mapOf("n" to 1))
        composeRule.onNodeWithText(refLabel, substring = true, useUnmergedTree = true).performTouchInput {
            click(Offset(16f, 12f))
        }
        composeRule.waitForIdle()
        assertEquals(listOf("img-1"), previewed)
        assertEquals("Inline image link click must not toggle user bubble fold", 0, toggleCount)
        assertEquals(true, expanded)
    }

    @Test
    fun userBubbleExpandedStatePersistsAcrossClientMsgIdReconciliation() {
        val store = newStore()
        var currentMsg by mutableStateOf(
            makeUserMessage("local_outbox_1", longPlainText, clientMsgId = "cli-user-fold-1"),
        )

        composeRule.setContent {
            PebbleTheme(dark = true) {
                val pal = LocalPalette.current.bot("alpha", 0)
                val listState = rememberLazyListState()
                ChatMessageList(
                    store = store,
                    botId = "alpha",
                    bot = null,
                    index = 0,
                    botName = "Alpha",
                    pal = pal,
                    inDesktopSidebar = false,
                    compact = true,
                    listState = listState,
                    timelineEntries = listOf(
                        TimelineEntry.Message(
                            msg = currentMsg,
                            showStamp = false,
                            stampText = "",
                            switchedSide = false,
                        ),
                    ),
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

        composeRule.onNodeWithTag("chat.bubble.expandToggle")
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "collapsed"))
            .performClick()
        composeRule.waitForIdle()
        assertEquals(true, store.expandedBubbleIds["cli-user-fold-1"])

        // Simulate server ack reconciling local id -> server id while keeping clientMsgId.
        currentMsg = currentMsg.copy(id = "srv_msg_99")
        composeRule.waitForIdle()
        composeRule.onNodeWithTag("chat.bubble.expandToggle")
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "expanded"))
    }
}
