package ai.pebble.android

import ai.pebble.android.data.MessageMedia
import ai.pebble.android.data.StageKind
import ai.pebble.android.data.StageRef
import ai.pebble.android.ui.desktop.StageStateOps
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class HtmlAttachmentStageTest {
    @Test
    fun htmlAttachmentDetectionHandlesMimeExtAndPending() {
        val htmlByMime = MessageMedia(
            id = "med_1798431373886_a8c99891.html",
            kind = "file",
            url = "/api/media/med_1798431373886_a8c99891.html",
            mimeType = "text/html; charset=utf-8",
            name = "pebble-chat-motion-preview.html",
            size = 139025L,
        )
        assertTrue(htmlByMime.isHtmlAttachment)

        val htmlByExt = MessageMedia(
            id = "med_1798431373886_a8c99892",
            kind = "file",
            url = "/api/media/med_1798431373886_a8c99892",
            mimeType = "application/octet-stream",
            name = "demo.HTM",
            size = 512L,
        )
        assertTrue(htmlByExt.isHtmlAttachment)

        val pendingHtml = MessageMedia(
            id = "pending_att_1",
            kind = "file",
            url = "/api/media/pending_att_1",
            mimeType = "text/html",
            name = "draft.html",
        )
        assertFalse(pendingHtml.isHtmlAttachment)

        val zipFile = MessageMedia(
            id = "med_1798431373886_a8c99893.zip",
            kind = "file",
            url = "/api/media/med_1798431373886_a8c99893.zip",
            mimeType = "application/zip",
            name = "bundle.zip",
        )
        assertFalse(zipFile.isHtmlAttachment)

        val imageFile = MessageMedia(
            id = "med_1798431373886_a8c99894.png",
            kind = "image",
            url = "/api/media/med_1798431373886_a8c99894.png",
            mimeType = "image/png",
            name = "preview.html.png",
        )
        assertFalse(imageFile.isHtmlAttachment)
    }

    @Test
    fun mediaFileTabAndStageRefPreserveMediaUrl() {
        val media = MessageMedia(
            id = "med_1798431373886_a8c99891.html",
            kind = "file",
            url = "/api/media/med_1798431373886_a8c99891.html",
            mimeType = "text/html; charset=utf-8",
            name = "pebble-chat-motion-preview.html",
            size = 139025L,
        )
        val tab = StageStateOps.mediaFileTab(media, botId = "forge")
        assertEquals("media:med_1798431373886_a8c99891.html", tab.id)
        assertEquals(StageKind.FILE, tab.kind)
        assertEquals("pebble-chat-motion-preview.html", tab.title)
        assertEquals("/api/media/med_1798431373886_a8c99891.html", tab.url)
        assertTrue(tab.isMediaFile)

        val wsTab = StageStateOps.fileTab("docs/index.html")
        assertFalse(wsTab.isMediaFile)

        val fromRef = StageStateOps.tabFromRef(
            ref = StageRef(
                id = "media:med_1798431373886_a8c99891.html",
                kind = "file",
                title = "pebble-chat-motion-preview.html",
                path = "pebble-chat-motion-preview.html",
                url = "/api/media/med_1798431373886_a8c99891.html",
            ),
            botId = "forge",
            filesTitle = "Files",
            desktopTitle = "Desktop",
            newTabTitle = "New Tab",
        )
        assertTrue(fromRef.isMediaFile)
        assertEquals("/api/media/med_1798431373886_a8c99891.html", fromRef.url)
    }

    @Test
    fun narrowViewportsOpenHtmlInFullscreenOverlayWithoutPollutingStageTabs() {
        assertTrue(ai.pebble.android.ui.nav.shouldUseFullscreenMediaPreview(widthDp = 364f, heightDp = 640f))
        assertTrue(ai.pebble.android.ui.nav.shouldUseFullscreenMediaPreview(widthDp = 800f, heightDp = 364f))
        assertTrue(ai.pebble.android.ui.nav.shouldUseFullscreenMediaPreview(widthDp = 768f, heightDp = 1024f))
        assertFalse(ai.pebble.android.ui.nav.shouldUseFullscreenMediaPreview(widthDp = 1280f, heightDp = 676f))

        val media = MessageMedia(
            id = "med_1798431373886_a8c99891.html",
            kind = "file",
            url = "/api/media/med_1798431373886_a8c99891.html",
            mimeType = "text/html; charset=utf-8",
            name = "pebble-chat-motion-preview.html",
            size = 139025L,
        )
        val narrowRouter = ai.pebble.android.ui.nav.PebbleRouter().apply { isWideStage = false }
        narrowRouter.openStage(botId = "forge", tab = StageStateOps.mediaFileTab(media, botId = "forge"))
        assertEquals("pebble-chat-motion-preview.html", narrowRouter.htmlPreview?.title)
        assertEquals("/api/media/med_1798431373886_a8c99891.html", narrowRouter.htmlPreview?.url)
        assertTrue(narrowRouter.botStages.isEmpty())
        assertEquals(null, narrowRouter.desktop)

        val wideRouter = ai.pebble.android.ui.nav.PebbleRouter().apply { isWideStage = true }
        wideRouter.openStage(botId = "forge", tab = StageStateOps.mediaFileTab(media, botId = "forge"))
        assertEquals(null, wideRouter.htmlPreview)
        assertEquals(1, wideRouter.botStages["forge"]?.tabs?.size)
        assertEquals("media:med_1798431373886_a8c99891.html", wideRouter.botStages["forge"]?.activeTabId)
        assertEquals("forge", wideRouter.desktop?.botId)
    }
}
