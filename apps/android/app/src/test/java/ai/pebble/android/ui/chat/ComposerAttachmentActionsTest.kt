package ai.pebble.android.ui.chat

import ai.pebble.android.data.PendingAttachment
import ai.pebble.android.data.botDraftKey
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ComposerAttachmentActionsTest {

    private val tinyPngBytes = byteArrayOf(
        0x89.toByte(), 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
        0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
    )
    private val tinyJpegBytes = byteArrayOf(
        0xFF.toByte(), 0xD8.toByte(), 0xFF.toByte(), 0xE0.toByte(), 0x00, 0x10,
    )
    private val tinyWebpBytes = byteArrayOf(
        'R'.code.toByte(), 'I'.code.toByte(), 'F'.code.toByte(), 'F'.code.toByte(),
        0x24, 0x00, 0x00, 0x00,
        'W'.code.toByte(), 'E'.code.toByte(), 'B'.code.toByte(), 'P'.code.toByte(),
    )
    private val tinyGifBytes = byteArrayOf(
        'G'.code.toByte(), 'I'.code.toByte(), 'F'.code.toByte(), '8'.code.toByte(), '9'.code.toByte(), 'a'.code.toByte(),
    )

    @Test
    fun sniffAndNormalizeImageFormatsAndFileNames() {
        assertEquals("image/png", sniffImageFormat(tinyPngBytes)?.mimeType)
        assertEquals("image/jpeg", sniffImageFormat(tinyJpegBytes)?.mimeType)
        assertEquals("image/webp", sniffImageFormat(tinyWebpBytes)?.mimeType)
        assertEquals("image/gif", sniffImageFormat(tinyGifBytes)?.mimeType)

        assertEquals("image/jpeg", normalizeComposerImageMime("image/jpg", "photo.jpg"))
        assertEquals("image/webp", normalizeComposerImageMime(null, "clip.webp"))
        assertEquals("image/png", normalizeComposerImageMime("application/octet-stream", "raw", tinyPngBytes))
        assertEquals("image/png", normalizeComposerImageMime(null, "noext"))

        assertEquals("shot.png", ensureComposerImageFileName("shot", "image/png"))
        assertEquals("shot.jpg", ensureComposerImageFileName("shot.png", "image/jpeg"))
        assertEquals("shot.jpeg", ensureComposerImageFileName("shot.jpeg", "image/jpeg"))
        assertEquals("pebble_image.webp", ensureComposerImageFileName("", "image/webp"))
    }

    @Test
    fun dragPayloadEncodeDecodeAndTargetValidation() {
        val payload = ComposerImageDragPayload(
            attachmentId = "att-1",
            sourceDraftKey = "bot:alpha",
            sourceBotId = "alpha",
            name = "diagram.png",
            mimeType = "image/png",
        )
        val decoded = ComposerImageDragPayload.decode(payload.encode())
        assertEquals(payload, decoded)
        assertNull(ComposerImageDragPayload.decode("not-json"))
        assertNull(ComposerImageDragPayload.decode("""{"attachmentId":"","sourceDraftKey":"bot:a"}"""))

        assertFalse(payload.canDropOnBot(""))
        assertFalse(payload.canDropOnBot("   "))
        assertFalse(payload.canDropOnBot("alpha"))
        assertTrue(payload.canDropOnBot("beta"))

        val taskPayload = ComposerImageDragPayload(
            attachmentId = "att-2",
            sourceDraftKey = "task:tsk_1",
            sourceBotId = "alpha",
        )
        assertFalse(taskPayload.canDropOnBot("alpha"))
        assertTrue(taskPayload.canDropOnBot("beta"))
    }

    @Test
    fun keyboardShortcutPolicyRespectsFocusAndModifiers() {
        val ids = listOf("img-1", "img-2")

        assertEquals(
            ComposerImageShortcutResult(ComposerImageShortcutAction.COPY, "img-1"),
            resolveComposerImageShortcut(
                selectedImageAttachmentId = "img-1",
                validImageAttachmentIds = ids,
                isInputFocused = false,
                hasSelectedInputText = false,
                isPrimaryModifierPressed = true,
                isAltPressed = false,
                isShiftPressed = false,
                keyLower = "c",
            ),
        )
        assertEquals(
            ComposerImageShortcutResult(ComposerImageShortcutAction.CUT, "img-2"),
            resolveComposerImageShortcut(
                selectedImageAttachmentId = "img-2",
                validImageAttachmentIds = ids,
                isInputFocused = false,
                hasSelectedInputText = false,
                isPrimaryModifierPressed = true,
                isAltPressed = false,
                isShiftPressed = false,
                keyLower = "x",
            ),
        )
        assertNull(
            resolveComposerImageShortcut(
                selectedImageAttachmentId = "img-1",
                validImageAttachmentIds = ids,
                isInputFocused = true,
                hasSelectedInputText = false,
                isPrimaryModifierPressed = true,
                isAltPressed = false,
                isShiftPressed = false,
                keyLower = "c",
            ),
        )
        assertNull(
            resolveComposerImageShortcut(
                selectedImageAttachmentId = "img-1",
                validImageAttachmentIds = ids,
                isInputFocused = false,
                hasSelectedInputText = true,
                isPrimaryModifierPressed = true,
                isAltPressed = false,
                isShiftPressed = false,
                keyLower = "x",
            ),
        )
        assertNull(
            resolveComposerImageShortcut(
                selectedImageAttachmentId = "img-1",
                validImageAttachmentIds = ids,
                isInputFocused = false,
                hasSelectedInputText = false,
                isPrimaryModifierPressed = true,
                isAltPressed = false,
                isShiftPressed = true,
                keyLower = "c",
            ),
        )
        assertNull(
            resolveComposerImageShortcut(
                selectedImageAttachmentId = "missing",
                validImageAttachmentIds = ids,
                isInputFocused = false,
                hasSelectedInputText = false,
                isPrimaryModifierPressed = true,
                isAltPressed = false,
                isShiftPressed = false,
                keyLower = "c",
            ),
        )
    }

    @Test
    fun planMoveRenumbersMultiImageDraftTokensAndIgnoresNonImages() {
        val fileAtt = PendingAttachment(id = "doc-1", name = "notes.md", isImage = false, mimeType = "text/markdown", uploadBytes = byteArrayOf(1, 2))
        val img1 = PendingAttachment(id = "img-1", name = "one.png", isImage = true, mimeType = "image/png", uploadBytes = tinyPngBytes)
        val img2 = PendingAttachment(id = "img-2", name = "two.png", isImage = true, mimeType = "image/png", uploadBytes = tinyPngBytes)
        val img3 = PendingAttachment(id = "img-3", name = "three.png", isImage = true, mimeType = "image/png", uploadBytes = tinyPngBytes)
        val existingTargetImg = PendingAttachment(id = "t-1", name = "existing.jpg", isImage = true, mimeType = "image/jpeg", uploadBytes = tinyJpegBytes)

        val plan = planComposerImageMoveToBot(
            sourceBotId = "bot-a",
            sourceDraftKey = botDraftKey("bot-a"),
            targetBotId = "bot-b",
            attachmentId = "img-1",
            sourceItems = listOf(fileAtt, img1, img2, img3),
            targetItems = listOf(existingTargetImg),
            sourceDraftText = "Compare [Image #1] with [Image #2] and [Image #3]",
            targetDraftText = "Check [Image #1]",
        )
        assertNotNull(plan)
        assertEquals(1, plan!!.sourceImageIndex)
        assertEquals(2, plan.targetImageIndex)
        assertEquals("Compare with [Image #1] and [Image #2]", plan.updatedSourceDraft)
        assertEquals("Check [Image #1] [Image #2] ", plan.updatedTargetDraft)

        assertNull(
            planComposerImageMoveToBot(
                sourceBotId = "bot-a",
                sourceDraftKey = botDraftKey("bot-a"),
                targetBotId = "bot-a",
                attachmentId = "img-1",
                sourceItems = listOf(img1),
                targetItems = emptyList(),
                sourceDraftText = "[Image #1]",
                targetDraftText = "",
            ),
        )
    }

    @Test
    fun transferableImageContentAndLocalBytesChecks() {
        val emptyImg = PendingAttachment(id = "e", name = "a.png", isImage = true, mimeType = "image/png")
        assertFalse(hasTransferableImageContent(emptyImg))
        assertNull(resolveLocalComposerImageBytes(emptyImg))

        val nonImg = PendingAttachment(id = "f", name = "a.txt", isImage = false, mimeType = "text/plain", uploadBytes = byteArrayOf(1))
        assertFalse(hasTransferableImageContent(nonImg))

        val previewOnly = PendingAttachment(id = "p", name = "p.png", isImage = true, mimeType = "image/png", previewBytes = tinyPngBytes)
        assertTrue(hasTransferableImageContent(previewOnly))
        assertEquals(tinyPngBytes.size, resolveLocalComposerImageBytes(previewOnly)?.size)

        val uploadPreferred = PendingAttachment(
            id = "u",
            name = "u.png",
            isImage = true,
            mimeType = "image/png",
            previewBytes = byteArrayOf(1, 2),
            uploadBytes = tinyPngBytes,
        )
        assertEquals(tinyPngBytes.size, resolveLocalComposerImageBytes(uploadPreferred)?.size)
    }
}
