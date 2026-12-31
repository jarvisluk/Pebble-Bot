package ai.pebble.android

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File

class Perf20261231dAndroidTest {

    private fun resolveSource(relPath: String): File {
        val direct = File(relPath)
        if (direct.exists()) return direct
        val fromApp = File("app/$relPath")
        if (fromApp.exists()) return fromApp
        val fromRepo = File("apps/android/app/$relPath")
        if (fromRepo.exists()) return fromRepo
        error("Could not locate source file: $relPath (cwd=${File(".").absolutePath})")
    }

    @Test
    fun chatScreen_stabilizesMarkdownImagePreviewHandler_andAvoidsEagerOrdering() {
        val src = resolveSource("src/main/java/ai/pebble/android/ui/chat/ChatScreen.kt").readText()
        assertFalse(
            "ChatScreen must not eagerly run a duplicate orderMessagesForDisplay pass on every message change",
            src.contains("val orderedMessages = remember(messages) { orderMessagesForDisplay(messages) }"),
        )
        assertTrue(
            "ChatScreen must stabilize openChatMarkdownImage via rememberUpdatedState",
            src.contains("val currentOpenChatMarkdownImage by rememberUpdatedState(::openChatMarkdownImage)"),
        )
        assertTrue(
            "ChatScreen markdownImageHandler must only key on botId to avoid invalidating all MarkdownText blocks",
            src.contains("val markdownImageHandler: (String, String) -> Unit = remember(botId) { { rawUrl, alt -> currentOpenChatMarkdownImage(rawUrl, alt) } }"),
        )
    }

    @Test
    fun collabSheet_stabilizesMarkdownImagePreviewHandler() {
        val src = resolveSource("src/main/java/ai/pebble/android/ui/chat/CollabSheet.kt").readText()
        assertTrue(
            "CollabSheet must stabilize openCollabMarkdownImage via rememberUpdatedState",
            src.contains("val currentOpenCollabMarkdownImage by rememberUpdatedState(::openCollabMarkdownImage)"),
        )
        assertTrue(
            "CollabSheet collabMdImageHandler must only key on (botId, peerId)",
            src.contains("val collabMdImageHandler: (String, String) -> Unit = remember(botId, peerId) { { rawUrl, alt -> currentOpenCollabMarkdownImage(rawUrl, alt) } }"),
        )
    }

    @Test
    fun stageTaskView_stabilizesMarkdownImagePreviewHandler_andAvoidsEagerGalleryList() {
        val src = resolveSource("src/main/java/ai/pebble/android/ui/desktop/StageTaskView.kt").readText()
        assertFalse(
            "StageTaskView must not eagerly allocate taskGalleryEntries on every streamItems update",
            src.contains("val taskGalleryEntries = remember(streamItems)"),
        )
        assertTrue(
            "StageTaskView must build gallery entries lazily on tap",
            src.contains("fun buildCurrentTaskGalleryEntries()"),
        )
        assertTrue(
            "StageTaskView must stabilize openTaskMarkdownImage via rememberUpdatedState",
            src.contains("val currentOpenTaskMarkdownImage by rememberUpdatedState(::openTaskMarkdownImage)"),
        )
        assertTrue(
            "StageTaskView taskMdImageHandler must only key on (botId, taskId)",
            src.contains("val taskMdImageHandler: (String, String) -> Unit = remember(botId, taskId) { { rawUrl, alt -> currentOpenTaskMarkdownImage(rawUrl, alt) } }"),
        )
    }
}
