package ai.pebble.android.ui.chat

import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.InboundAttachmentResponse
import ai.pebble.android.data.MessageMedia
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.PendingAttachment
import ai.pebble.android.data.botDraftKey
import ai.pebble.android.data.chatDraftSyncToken
import ai.pebble.android.data.getChatDraft
import ai.pebble.android.data.getChatDraftAttachments
import ai.pebble.android.data.setChatDraft
import ai.pebble.android.data.setChatDraftAttachments
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleTheme
import ai.pebble.android.voice.VoiceEngineListener
import ai.pebble.android.voice.VoiceEngineMode
import ai.pebble.android.voice.VoiceInputController
import ai.pebble.android.voice.VoiceLanguage
import ai.pebble.android.voice.VoiceRecognitionEngine
import ai.pebble.android.voice.VoiceSettings
import android.content.ClipData
import android.content.ClipDescription
import android.content.ClipboardManager
import android.content.Context
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.text.input.TextFieldState
import androidx.compose.foundation.text.input.setTextAndPlaceCursorAtEnd
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.longClick
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTouchInput
import androidx.test.core.app.ApplicationProvider
import kotlinx.coroutines.test.runTest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34], qualifiers = "w411dp-h915dp-xxhdpi")
class ChatComposerImageActionsUiTest {

    @get:Rule
    val composeRule = createComposeRule()

    @Before
    @After
    fun clearFileProviderCache() {
        resetRobolectricFileProviderCache()
    }

    private val tinyPngBytes = byteArrayOf(
        0x89.toByte(), 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
        0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
    )
    private val tinyJpegBytes = byteArrayOf(
        0xFF.toByte(), 0xD8.toByte(), 0xFF.toByte(), 0xE0.toByte(), 0x00, 0x10,
    )

    private class NoopVoiceEngine(override val kind: VoiceEngineMode) : VoiceRecognitionEngine {
        override val isAvailable: Boolean = true
        override fun start(language: VoiceLanguage, listener: VoiceEngineListener, hotwords: List<String>) {}
        override fun stop() {}
        override fun cancel() {}
        override fun release() {}
    }

    private fun appContext(): Context = ApplicationProvider.getApplicationContext()

    private fun newStore(lang: String = "en"): PebbleStore =
        PebbleStore(appContext()).apply { updateLangPref(lang) }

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
    fun longPressImageThumbnailOpensCopyAndCutMenuAndDispatchesActions() {
        val store = newStore("en")
        val textFieldState = TextFieldState(initialText = "See [Image #1] and [Image #2]")
        val controller = newController(textFieldState)
        val pending = mutableStateListOf(
            PendingAttachment(
                id = "img-1",
                name = "first.png",
                isImage = true,
                mimeType = "image/png",
                uploadBytes = tinyPngBytes,
                previewBytes = tinyPngBytes,
                uploading = false,
            ),
            PendingAttachment(
                id = "img-2",
                name = "second.png",
                isImage = true,
                mimeType = "image/png",
                uploadBytes = tinyPngBytes,
                previewBytes = tinyPngBytes,
                uploading = false,
            ),
        )
        val copied = mutableListOf<String>()
        val cut = mutableListOf<String>()
        val previewed = mutableListOf<String>()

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
                        pendingAttachments = pending,
                        onUpdateInput = { next -> textFieldState.setTextAndPlaceCursorAtEnd(next) },
                        onDismissAutocomplete = {},
                        onRemoveAttachment = { id -> pending.removeAll { it.id == id } },
                        onPickPhotos = {},
                        onPickFiles = {},
                        onInterrupt = {},
                        onSubmit = {},
                        onError = {},
                        onPreviewAttachment = { att -> previewed.add(att.id) },
                        onCopyImageAttachment = { att -> copied.add(att.id) },
                        onCutImageAttachment = { att ->
                            cut.add(att.id)
                            val idx = pending.filter { it.isImage }.indexOfFirst { it.id == att.id } + 1
                            if (idx > 0) {
                                textFieldState.setTextAndPlaceCursorAtEnd(
                                    removeImageTokenFromDraft(textFieldState.text.toString(), idx),
                                )
                            }
                            pending.removeAll { it.id == att.id }
                        },
                        draftKey = "bot:bot-1",
                        uploadBotId = "bot-1",
                        voiceControllerOverride = controller,
                    )
                }
            }
        }

        // Short click previews image without triggering remove badge.
        composeRule.onNodeWithTag("chat.composer.image.img-1").performClick()
        composeRule.waitForIdle()
        assertEquals(listOf("img-1"), previewed)

        // Long press opens menu with Copy image & Cut image.
        composeRule.onNodeWithTag("chat.composer.image.img-1").performTouchInput { longClick() }
        composeRule.waitForIdle()
        composeRule.onNodeWithTag("chat.composer.attMenu.copy").assertIsDisplayed()
        composeRule.onNodeWithTag("chat.composer.attMenu.cut").assertIsDisplayed()
        composeRule.onNodeWithText("Copy image").assertIsDisplayed()
        composeRule.onNodeWithText("Cut image").assertIsDisplayed()

        // Copy keeps attachment & draft tokens intact.
        composeRule.onNodeWithTag("chat.composer.attMenu.copy").performClick()
        composeRule.waitForIdle()
        assertEquals(listOf("img-1"), copied)
        assertEquals(2, pending.size)
        assertEquals("See [Image #1] and [Image #2]", textFieldState.text.toString())

        // Long press again and Cut removes image #1 and renumbers #2 -> #1.
        composeRule.onNodeWithTag("chat.composer.image.img-1").performTouchInput { longClick() }
        composeRule.waitForIdle()
        composeRule.onNodeWithTag("chat.composer.attMenu.cut").performClick()
        composeRule.waitForIdle()
        assertEquals(listOf("img-1"), cut)
        assertEquals(listOf("img-2"), pending.map { it.id })
        assertEquals("See and [Image #1]", textFieldState.text.toString())
    }

    @Test
    fun localizedChineseMenuLabelsRenderCorrectly() {
        val store = newStore("zh-CN")
        val textFieldState = TextFieldState()
        val controller = newController(textFieldState)
        val pending = mutableStateListOf(
            PendingAttachment(
                id = "img-zh",
                name = "photo.png",
                isImage = true,
                mimeType = "image/png",
                uploadBytes = tinyPngBytes,
                previewBytes = tinyPngBytes,
                uploading = false,
            ),
        )

        composeRule.setContent {
            PebbleTheme(dark = true) {
                val pal = LocalPalette.current.bot("bot-1", 0)
                Box(modifier = Modifier.fillMaxSize()) {
                    ChatComposer(
                        store = store,
                        botId = "bot-1",
                        bot = null,
                        botName = "Pebble",
                        pal = pal,
                        compact = false,
                        inDesktopSidebar = false,
                        textFieldState = textFieldState,
                        sending = false,
                        showStop = false,
                        slashQuery = null,
                        filteredCommands = emptyList(),
                        activeMentionRange = null,
                        mentions = emptyList(),
                        pendingAttachments = pending,
                        onUpdateInput = { next -> textFieldState.setTextAndPlaceCursorAtEnd(next) },
                        onDismissAutocomplete = {},
                        onRemoveAttachment = {},
                        onPickPhotos = {},
                        onPickFiles = {},
                        onInterrupt = {},
                        onSubmit = {},
                        onError = {},
                        onCopyImageAttachment = {},
                        onCutImageAttachment = {},
                        draftKey = "bot:bot-1",
                        uploadBotId = "bot-1",
                        voiceControllerOverride = controller,
                    )
                }
            }
        }

        composeRule.onNodeWithTag("chat.composer.image.img-zh").performTouchInput { longClick() }
        composeRule.waitForIdle()
        composeRule.onNodeWithText(store.t("imgPreviewCopy")).assertIsDisplayed()
        composeRule.onNodeWithText(store.t("composerCutImage")).assertIsDisplayed()
    }

    @Test
    fun copyAndCutWriteClipboardUriAndGuardOnFailureOrOversize() = runTest {
        val ctx = appContext()
        val store = newStore("en")
        val cm = ctx.getSystemService(ClipboardManager::class.java)!!
        cm.setPrimaryClip(ClipData.newPlainText("clear", ""))

        val att = PendingAttachment(
            id = "clip-1",
            name = "diagram.png",
            isImage = true,
            mimeType = "image/png",
            uploadBytes = tinyPngBytes,
            previewBytes = tinyPngBytes,
            uploading = false,
        )

        val copied = copyPendingImageAttachmentToClipboard(ctx, store, att)
        assertTrue(copied)
        assertTrue(hasClipboardAttachment(ctx))
        val uris = readClipboardUris(ctx)
        assertEquals(1, uris.size)
        assertTrue(uris.first().toString().contains("diagram.png"))
        assertEquals(ClipDescription.MIMETYPE_TEXT_URILIST, cm.primaryClipDescription?.getMimeType(1))

        val removed = mutableListOf<String>()
        val cutOk = cutPendingImageAttachmentToClipboard(ctx, store, att, onRemove = { removed.add(it) })
        assertTrue(cutOk)
        assertEquals(listOf("clip-1"), removed)

        val emptyAtt = PendingAttachment(id = "clip-empty", name = "missing.png", isImage = true, mimeType = "image/png")
        val cutFail = cutPendingImageAttachmentToClipboard(ctx, store, emptyAtt, onRemove = { removed.add(it) })
        assertFalse(cutFail)
        assertEquals(listOf("clip-1"), removed)

        val hugeBytes = ByteArray(MAX_COMPOSER_CLIPBOARD_IMAGE_BYTES + 1)
        val hugeAtt = PendingAttachment(id = "clip-huge", name = "huge.png", isImage = true, mimeType = "image/png", uploadBytes = hugeBytes)
        val hugeCut = cutPendingImageAttachmentToClipboard(ctx, store, hugeAtt, onRemove = { removed.add(it) })
        assertFalse(hugeCut)
        assertEquals(listOf("clip-1"), removed)

        val remoteAtt = PendingAttachment(
            id = "clip-remote",
            name = "remote.jpg",
            isImage = true,
            mimeType = "image/jpeg",
            media = MessageMedia(id = "m-1", kind = "image", url = "/api/media/m-1", mimeType = "image/jpeg"),
            uploading = false,
        )
        val remoteCopied = copyPendingImageAttachmentToClipboard(
            context = ctx,
            store = store,
            att = remoteAtt,
            bytesFetcher = { tinyJpegBytes },
        )
        assertTrue(remoteCopied)
        assertTrue(readClipboardUris(ctx).first().toString().contains("remote.jpg"))
    }

    @Test
    fun moveComposerImageAttachmentUpdatesBothDraftsAndBumpsSyncTokens() {
        val store = newStore("en")
        store.bots = listOf(
            BotStatus(id = "bot-a", name = "Alpha"),
            BotStatus(id = "bot-b", name = "Beta"),
        )

        val srcKey = botDraftKey("bot-a")
        val dstKey = botDraftKey("bot-b")
        val att1 = PendingAttachment(
            id = "att-1",
            name = "first.png",
            isImage = true,
            mimeType = "image/png",
            media = MessageMedia(id = "staged-old", kind = "image", url = "/api/media/staged-old", mimeType = "image/png"),
            uploadBytes = tinyPngBytes,
            previewBytes = tinyPngBytes,
            uploading = false,
        )
        val att2 = PendingAttachment(
            id = "att-2",
            name = "second.png",
            isImage = true,
            mimeType = "image/png",
            uploadBytes = tinyPngBytes,
            previewBytes = tinyPngBytes,
            uploading = false,
        )
        store.setChatDraft(srcKey, "Look [Image #1] and [Image #2]")
        store.setChatDraftAttachments(srcKey, listOf(att1, att2))
        store.setChatDraft(dstKey, "For Beta")

        val beforeSrcToken = store.chatDraftSyncToken(srcKey)
        val beforeDstToken = store.chatDraftSyncToken(dstKey)
        val deletedStaged = mutableListOf<Pair<String, String>>()
        val uploadedTargets = mutableListOf<String>()

        val payload = ComposerImageDragPayload(
            attachmentId = "att-1",
            sourceDraftKey = srcKey,
            sourceBotId = "bot-a",
            name = "first.png",
            mimeType = "image/png",
        )
        val moved = store.moveComposerImageAttachment(
            payload = payload,
            targetBotId = "bot-b",
            uploadOverride = { botId, _, name, mime, _ ->
                uploadedTargets.add(botId)
                InboundAttachmentResponse(
                    media = MessageMedia(id = "staged-new", kind = "image", name = name, mimeType = mime, url = "/api/media/staged-new"),
                )
            },
            deleteStagedOverride = { botId, mediaId -> deletedStaged.add(botId to mediaId) },
        )

        assertTrue(moved)
        assertEquals("Look and [Image #1]", store.getChatDraft(srcKey))
        assertEquals(listOf("att-2"), store.getChatDraftAttachments(srcKey).map { it.id })
        assertEquals("For Beta [Image #1] ", store.getChatDraft(dstKey))
        assertEquals(1, store.getChatDraftAttachments(dstKey).size)
        assertEquals("first.png", store.getChatDraftAttachments(dstKey).first().name)
        assertTrue(store.chatDraftSyncToken(srcKey) > beforeSrcToken)
        assertTrue(store.chatDraftSyncToken(dstKey) > beforeDstToken)
        assertEquals(listOf("bot-a" to "staged-old"), deletedStaged)
        assertEquals(listOf("bot-b"), uploadedTargets)
    }
}
