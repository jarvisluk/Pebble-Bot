package ai.pebble.android.ui.chat

import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.PendingAttachment
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleTheme
import ai.pebble.android.voice.VoiceEngineListener
import ai.pebble.android.voice.VoiceEngineMode
import ai.pebble.android.voice.VoiceInputController
import ai.pebble.android.voice.VoiceLanguage
import ai.pebble.android.voice.VoiceRecognitionEngine
import ai.pebble.android.voice.VoiceSettings
import android.content.Context
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.text.input.TextFieldState
import androidx.compose.foundation.text.input.setTextAndPlaceCursorAtEnd
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performSemanticsAction
import androidx.compose.ui.test.performTextInput
import androidx.test.core.app.ApplicationProvider
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34], qualifiers = "w411dp-h915dp-xxhdpi")
class ChatComposerLongPasteUiTest {

    @get:Rule
    val composeRule = createComposeRule()

    private class NoopVoiceEngine(override val kind: VoiceEngineMode) : VoiceRecognitionEngine {
        override val isAvailable: Boolean = true
        override fun start(language: VoiceLanguage, listener: VoiceEngineListener, hotwords: List<String>) {}
        override fun stop() {}
        override fun cancel() {}
        override fun release() {}
    }

    private fun newStore(): PebbleStore {
        val ctx = ApplicationProvider.getApplicationContext<Context>()
        return PebbleStore(ctx).apply { updateLangPref("en") }
    }

    private fun newController(textFieldState: TextFieldState): VoiceInputController =
        VoiceInputController(
            settingsProvider = { VoiceSettings(unfocusedLongPressEnabled = false) },
            systemEngine = NoopVoiceEngine(VoiceEngineMode.SYSTEM),
            localEngine = NoopVoiceEngine(VoiceEngineMode.LOCAL),
            hasAudioPermission = { true },
            onRequestAudioPermission = {},
            onCommitText = { text, _ -> textFieldState.setTextAndPlaceCursorAtEnd(text) },
        )

    @Test
    fun typingPast8000CharsIsNotBlocked() {
        val store = newStore()
        val initial = "a".repeat(8_005)
        val textFieldState = TextFieldState(initialText = initial)
        val controller = newController(textFieldState)
        val pastedList = mutableListOf<String>()

        composeRule.setContent {
            PebbleTheme(dark = false) {
                val pal = LocalPalette.current.bot("bot-1", 0)
                Box(modifier = Modifier.fillMaxSize()) {
                    ChatComposer(
                        store = store,
                        botId = "bot-1",
                        bot = null,
                        botName = "Pebble",
                        pal = pal,
                        compact = true,
                        inDesktopSidebar = false,
                        textFieldState = textFieldState,
                        sending = false,
                        showStop = false,
                        slashQuery = null,
                        filteredCommands = emptyList(),
                        activeMentionRange = null,
                        mentions = emptyList(),
                        pendingAttachments = emptyList(),
                        onUpdateInput = { next -> textFieldState.setTextAndPlaceCursorAtEnd(next) },
                        onDismissAutocomplete = {},
                        onRemoveAttachment = {},
                        onPickPhotos = {},
                        onPickFiles = {},
                        onInterrupt = {},
                        onSubmit = {},
                        onError = {},
                        onPasteLongText = { pastedList.add(it) },
                        voiceControllerOverride = controller,
                    )
                }
            }
        }

        composeRule.onNodeWithTag("voice_composer_input").performClick()
        composeRule.onNodeWithTag("voice_composer_input").performTextInput("hello")
        composeRule.waitForIdle()

        assertEquals(8_010, textFieldState.text.length)
        assertTrue(textFieldState.text.toString().contains("hello"))
        assertTrue(pastedList.isEmpty())
    }

    @Test
    fun bulkPasteOverThresholdRevertsFieldAndInvokesOnPasteLongText() {
        val store = newStore()
        val textFieldState = TextFieldState()
        val controller = newController(textFieldState)
        val pastedList = mutableListOf<String>()

        composeRule.setContent {
            PebbleTheme(dark = false) {
                val pal = LocalPalette.current.bot("bot-1", 0)
                Box(modifier = Modifier.fillMaxSize()) {
                    ChatComposer(
                        store = store,
                        botId = "bot-1",
                        bot = null,
                        botName = "Pebble",
                        pal = pal,
                        compact = true,
                        inDesktopSidebar = false,
                        textFieldState = textFieldState,
                        sending = false,
                        showStop = false,
                        slashQuery = null,
                        filteredCommands = emptyList(),
                        activeMentionRange = null,
                        mentions = emptyList(),
                        pendingAttachments = emptyList(),
                        onUpdateInput = { next -> textFieldState.setTextAndPlaceCursorAtEnd(next) },
                        onDismissAutocomplete = {},
                        onRemoveAttachment = {},
                        onPickPhotos = {},
                        onPickFiles = {},
                        onInterrupt = {},
                        onSubmit = {},
                        onError = {},
                        onPasteLongText = { pastedList.add(it) },
                        voiceControllerOverride = controller,
                    )
                }
            }
        }

        val longPaste = "L".repeat(5_000)
        composeRule.onNodeWithTag("voice_composer_input").performClick()
        composeRule.onNodeWithTag("voice_composer_input").performTextInput(longPaste)
        composeRule.waitForIdle()

        assertEquals("", textFieldState.text.toString())
        assertEquals(1, pastedList.size)
        assertEquals(longPaste, pastedList.first())
    }

    @Test
    fun stagedTextAttachmentChipRendersMetadataOpensPreviewAndRevertsToDraft() {
        val store = newStore()
        val textFieldState = TextFieldState(initialText = "Intro")
        val controller = newController(textFieldState)
        val body = "# Release Notes\n\n" + "Detail line.\n".repeat(400)
        val att = PendingAttachment(
            id = "att-md-1",
            name = "Release-Notes.md",
            isImage = false,
            mimeType = "text/markdown",
            uploadBytes = body.toByteArray(Charsets.UTF_8),
            uploading = false,
            progress = 100,
            pastedText = body,
            charCount = body.length,
            lineCount = countTextLines(body),
        )
        val attachments = mutableStateListOf(att)
        var previewedId by mutableStateOf<String?>(null)

        composeRule.setContent {
            PebbleTheme(dark = false) {
                val pal = LocalPalette.current.bot("bot-1", 0)
                Box(modifier = Modifier.fillMaxSize()) {
                    ChatComposer(
                        store = store,
                        botId = "bot-1",
                        bot = null,
                        botName = "Pebble",
                        pal = pal,
                        compact = true,
                        inDesktopSidebar = false,
                        textFieldState = textFieldState,
                        sending = false,
                        showStop = false,
                        slashQuery = null,
                        filteredCommands = emptyList(),
                        activeMentionRange = null,
                        mentions = emptyList(),
                        pendingAttachments = attachments,
                        onUpdateInput = { next -> textFieldState.setTextAndPlaceCursorAtEnd(next) },
                        onDismissAutocomplete = {},
                        onRemoveAttachment = { id -> attachments.removeAll { it.id == id } },
                        onPickPhotos = {},
                        onPickFiles = {},
                        onInterrupt = {},
                        onSubmit = {},
                        onError = {},
                        onPreviewAttachment = { target -> previewedId = target.id },
                        voiceControllerOverride = controller,
                    )
                    previewedId?.let { id ->
                        val active = attachments.firstOrNull { it.id == id }
                        if (active != null) {
                            TextAttachmentPreviewSheet(
                                store = store,
                                source = TextAttachmentPreviewSource.Staged(active),
                                currentDraftLength = textFieldState.text.length,
                                onRevertToText = { target, pastedText ->
                                    val merged = mergeRevertedTextIntoDraft(textFieldState.text.toString(), pastedText)
                                    attachments.removeAll { it.id == target.id }
                                    textFieldState.setTextAndPlaceCursorAtEnd(merged)
                                },
                                onRemoveStaged = { target -> attachments.removeAll { it.id == target.id } },
                                onDismiss = { previewedId = null },
                            )
                        }
                    }
                }
            }
        }

        composeRule.onNodeWithText("Release-Notes.md").assertIsDisplayed()
        composeRule.onNodeWithText("MD · ${formatCompactCharCount(body.length)}").assertIsDisplayed()

        composeRule.onNodeWithTag("chat.composer.attachment.att-md-1").performClick()
        composeRule.waitForIdle()

        composeRule.onNodeWithTag("textAttachmentPreview.sheet").assertIsDisplayed()
        composeRule.onNodeWithTag("textAttachmentPreview.modeToggle").assertIsDisplayed()
        composeRule.onNodeWithTag("textAttachmentPreview.revertToText").assertIsDisplayed()
        composeRule.onNodeWithTag("textAttachmentPreview.revertToText").performSemanticsAction(SemanticsActions.OnClick)
        composeRule.waitForIdle()

        assertTrue(
            "Expected attachment removed after revert; remaining=${attachments.size}, draftLen=${textFieldState.text.length}, previewedId=$previewedId",
            attachments.isEmpty(),
        )
        assertEquals("Intro\n\n$body", textFieldState.text.toString())
        composeRule.onNodeWithTag("textAttachmentPreview.sheet").assertDoesNotExist()
    }

    @Test
    fun oversizedStagedAttachmentShowsInlineRevertWarningAndKeepsAttachment() {
        val store = newStore()
        val textFieldState = TextFieldState(initialText = "Draft")
        val hugeBody = "H".repeat(COMPOSER_REVERT_MAX_CHARS + 500)
        val att = PendingAttachment(
            id = "att-huge-1",
            name = "pasted-text-120000.txt",
            isImage = false,
            mimeType = "text/plain",
            uploadBytes = hugeBody.toByteArray(Charsets.UTF_8),
            uploading = false,
            progress = 100,
            pastedText = hugeBody,
            charCount = hugeBody.length,
            lineCount = 1,
        )
        var reverted = false
        var dismissed = false

        composeRule.setContent {
            PebbleTheme(dark = false) {
                TextAttachmentPreviewSheet(
                    store = store,
                    source = TextAttachmentPreviewSource.Staged(att),
                    currentDraftLength = textFieldState.text.length,
                    onRevertToText = { _, _ -> reverted = true },
                    onRemoveStaged = {},
                    onDismiss = { dismissed = true },
                )
            }
        }

        composeRule.onNodeWithTag("textAttachmentPreview.sheet").assertIsDisplayed()
        composeRule.onNodeWithTag("textAttachmentPreview.revertWarning").assertDoesNotExist()
        composeRule.onNodeWithTag("textAttachmentPreview.revertToText").performSemanticsAction(SemanticsActions.OnClick)
        composeRule.waitForIdle()

        composeRule.onNodeWithTag("textAttachmentPreview.revertWarning").assertIsDisplayed()
        assertEquals(false, reverted)
        assertEquals(false, dismissed)
        assertEquals("Draft", textFieldState.text.toString())
    }
}
