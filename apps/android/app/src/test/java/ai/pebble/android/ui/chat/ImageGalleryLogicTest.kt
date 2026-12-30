package ai.pebble.android.ui.chat

import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.MessageMedia
import ai.pebble.android.data.PendingAttachment
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class ImageGalleryLogicTest {

    @Test
    fun messageMediaIsImageHandlesFileKindWithImageMimeOrExtension() {
        assertTrue(MessageMedia(id = "m1", kind = "image", url = "/api/media/m1").isImage)
        assertTrue(MessageMedia(id = "m2", kind = "file", url = "/api/media/m2", mimeType = "image/png", name = "shot.png").isImage)
        assertTrue(MessageMedia(id = "m3", kind = "file", url = "/api/media/m3", mimeType = "application/octet-stream", name = "photo.HEIC").isImage)
        assertTrue(MessageMedia(id = "m4", kind = "file", url = "/api/media/m4", name = "chart.webp").isImage)
        assertFalse(MessageMedia(id = "m5", kind = "file", url = "/api/media/m5", mimeType = "application/pdf", name = "doc.pdf").isImage)
        assertFalse(MessageMedia(id = "m6", kind = "file", url = "/api/media/m6", mimeType = "text/plain", name = "notes.txt").isImage)
        assertFalse(MessageMedia(id = "m7", kind = "file", url = "/api/media/m7", mimeType = "image/svg+xml", name = "icon.svg").isImage)
    }

    @Test
    fun extractMarkdownImagesSkipsCodeBlocksAndUnsafeUrls() {
        val md = listOf(
            "Intro ![a](https://example.com/a.png \"cap\") and `![code](https://example.com/code.png)`",
            "```md",
            "![fenced](https://example.com/fenced.png)",
            "```",
            "Local ![media](/api/media/img_1) and bad ![xss](javascript:alert(1)) and rel ![r](chart.png)",
        ).joinToString("\n")
        val imgs = extractMarkdownImages(md)
        assertEquals(
            listOf(
                ExtractedMarkdownImage(url = "https://example.com/a.png", alt = "a"),
                ExtractedMarkdownImage(url = "/api/media/img_1", alt = "media"),
            ),
            imgs,
        )
    }

    @Test
    fun buildChatImageGalleryCollectsAcrossMessagesAndResolvesIndices() {
        val messages = listOf(
            ChatMessage(
                id = "msg-1",
                role = "user",
                text = "See [Image #1]",
                media = listOf(
                    MessageMedia(id = "u1", kind = "image", url = "/api/media/u1", name = "u1.png", mimeType = "image/png"),
                    MessageMedia(id = "f1", kind = "file", url = "/api/media/f1", name = "spec.pdf", mimeType = "application/pdf"),
                ),
            ),
            ChatMessage(
                id = "msg-2",
                role = "assistant",
                text = "Rendered ![plot](https://example.com/plot.png)",
                media = listOf(
                    MessageMedia(id = "b1", kind = "file", url = "/api/media/b1", name = "export.jpg", mimeType = "image/jpeg"),
                ),
            ),
        )
        val gallery = buildChatImageGallery(messages, allowForward = true)
        assertEquals(3, gallery.size)
        assertEquals("media:msg-1:u1", gallery[0].id)
        assertTrue(gallery[0].canForward)
        assertEquals("media:msg-2:b1", gallery[1].id)
        assertEquals("md:msg-2:0", gallery[2].id)
        assertEquals(1, findGalleryIndexByMedia(gallery, MessageMedia(id = "b1", kind = "file", url = "/api/media/b1")))
        assertEquals(2, findGalleryIndexByUrl(gallery, "https://example.com/plot.png", "msg-2"))
    }

    @Test
    fun buildStagedImageGalleryHidesForwardAndIncludesLocalBytes() {
        val staged = listOf(
            PendingAttachment(id = "s1", name = "paste.png", isImage = true, mimeType = "image/png", uploadBytes = byteArrayOf(1, 2, 3)),
            PendingAttachment(id = "s2", name = "notes.txt", isImage = false, mimeType = "text/plain", uploadBytes = byteArrayOf(4)),
            PendingAttachment(
                id = "s3",
                name = "photo.jpg",
                isImage = false,
                mimeType = "image/jpeg",
                media = MessageMedia(id = "m9", kind = "file", url = "/api/media/m9", name = "photo.jpg", mimeType = "image/jpeg"),
            ),
        )
        val gallery = buildStagedImageGallery(staged)
        assertEquals(2, gallery.size)
        assertFalse(gallery[0].canForward)
        assertEquals("staged:s1", gallery[0].id)
        assertFalse(gallery[1].canForward)
        assertEquals("/api/media/m9", gallery[1].url)
    }

    @Test
    fun zoomAndPanClampingStayWithinViewportBounds() {
        assertEquals(1f, clampGalleryZoomScale(0.3f), 0.001f)
        assertEquals(5f, clampGalleryZoomScale(9f), 0.001f)
        assertEquals(2.5f, clampGalleryZoomScale(2.5f), 0.001f)
        assertEquals(0f to 0f, clampGalleryPanOffset(50f, -40f, 1f, 800f, 600f, 400f, 300f))
        assertEquals(200f to -150f, clampGalleryPanOffset(900f, -900f, 3f, 800f, 600f, 400f, 300f))
    }
}
