package ai.pebble.android.data

import kotlinx.serialization.encodeToString
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ForwardMessageLogicTest {

    @Test
    fun buildForwardPreviewSnippet_collapsesLinesAndTruncates() {
        assertEquals("", buildForwardPreviewSnippet(null))
        assertEquals("", buildForwardPreviewSnippet("   \n\n  "))
        assertEquals("hello world", buildForwardPreviewSnippet("  hello\n\n  world  "))
        assertEquals("abcde…", buildForwardPreviewSnippet("abcdefghij", maxLen = 5))
    }

    @Test
    fun buildPendingForward_populatesFieldsForAssistantAndUser() {
        val img = MessageMedia(id = "m1", kind = "image", url = "/api/media/m1", name = "shot.png")
        val assistantMsg = ChatMessage(
            id = "msg_1",
            role = "assistant",
            text = "  summary text  ",
            media = listOf(img),
            createdAt = "2026-12-29T10:00:00Z",
        )
        val pendingA = buildPendingForward("bot_a", "Alpha", assistantMsg)
        assertEquals("bot_a", pendingA.sourceBotId)
        assertEquals("Alpha", pendingA.sourceBotName)
        assertEquals("msg_1", pendingA.messageId)
        assertEquals("assistant", pendingA.role)
        assertEquals("Alpha", pendingA.senderName)
        assertEquals("summary text", pendingA.text)
        assertEquals(listOf(img), pendingA.media)

        val userMsg = ChatMessage(id = "msg_2", role = "user", text = "hi")
        val pendingU = buildPendingForward("bot_a", "", userMsg)
        assertEquals("bot_a", pendingU.sourceBotName)
        assertEquals("user", pendingU.senderName)
        assertNull(pendingU.media)
    }

    @Test
    fun resolveForwardedMessageParts_fallsBackToV1WhenHasPayloadFalseOrMissing() {
        val noFwd = ChatMessage(id = "m0", role = "user", text = "plain")
        assertFalse(resolveForwardedMessageParts(noFwd).isStructured)

        val v1Null = ChatMessage(
            id = "m1",
            role = "user",
            text = "legacy text",
            forwardedFrom = MessageForwardedFrom(botId = "b1", botName = "B1", messageId = "src1"),
        )
        assertFalse(resolveForwardedMessageParts(v1Null).isStructured)

        val v1False = ChatMessage(
            id = "m2",
            role = "user",
            text = "legacy text",
            forwardedFrom = MessageForwardedFrom(
                botId = "b1",
                botName = "B1",
                messageId = "src1",
                text = "ignored",
                hasPayload = false,
            ),
        )
        assertFalse(resolveForwardedMessageParts(v1False).isStructured)
    }

    @Test
    fun resolveForwardedMessageParts_separatesForwardedAndCommentPayloadAndMedia() {
        val srcImg = MessageMedia(id = "src_img", kind = "image", url = "/api/media/src_img", name = "src.png")
        val srcFile = MessageMedia(id = "src_doc", kind = "file", url = "/api/media/src_doc", name = "spec.pdf")
        val noteImg = MessageMedia(id = "note_img", kind = "image", url = "/api/media/note_img", name = "note.png")
        val noteFile = MessageMedia(id = "note_doc", kind = "file", url = "/api/media/note_doc", name = "log.txt")
        val msg = ChatMessage(
            id = "m3",
            role = "user",
            text = "please check\n\noriginal content",
            media = listOf(srcImg, srcFile, noteImg, noteFile),
            forwardedFrom = MessageForwardedFrom(
                botId = "b1",
                botName = "Bot One",
                messageId = "src3",
                text = "  original content  ",
                mediaIds = listOf("src_img", "src_doc"),
                comment = "  please check  ",
                hasPayload = true,
            ),
        )

        val parts = resolveForwardedMessageParts(msg)
        assertTrue(parts.isStructured)
        assertEquals("original content", parts.forwardedText)
        assertEquals("please check", parts.commentText)
        assertEquals(listOf(srcImg, srcFile), parts.forwardedMedia)
        assertEquals(listOf(noteImg, noteFile), parts.commentMedia)
    }

    @Test
    fun messageForwardedFrom_decodesV1AndV2Json() {
        val v1Json = """{"botId":"b1","botName":"Alpha","messageId":"m1"}"""
        val v1 = HubJson.decodeFromString<MessageForwardedFrom>(v1Json)
        assertEquals("b1", v1.botId)
        assertNull(v1.hasPayload)
        assertNull(v1.text)
        assertNull(v1.mediaIds)
        assertNull(v1.comment)

        val v2Json = """{"botId":"b1","botName":"Alpha","messageId":"m1","text":"src","mediaIds":["a1"],"comment":"note","hasPayload":true}"""
        val v2 = HubJson.decodeFromString<MessageForwardedFrom>(v2Json)
        assertEquals(true, v2.hasPayload)
        assertEquals("src", v2.text)
        assertEquals(listOf("a1"), v2.mediaIds)
        assertEquals("note", v2.comment)
    }

    @Test
    fun outboxBotEntry_withPendingForward_projectsStructuredChatMessageAndRoundTripsJson() {
        val srcMedia = MessageMedia(id = "src_m1", kind = "image", url = "/api/media/src_m1", name = "src.png")
        val pending = PendingForward(
            sourceBotId = "bot_src",
            sourceBotName = "SourceBot",
            messageId = "msg_src",
            role = "assistant",
            senderName = "SourceBot",
            createdAt = "2026-12-29T09:00:00Z",
            text = "original body",
            media = listOf(srcMedia),
        )
        val noteAtt = OutboxAttachment(
            mediaId = "note_m1",
            name = "extra.txt",
            mimeType = "text/plain",
            isImage = false,
            url = "/api/media/note_m1",
        )
        val entry = OutboxBotEntry(
            scope = "profile:local",
            botId = "bot_dst",
            clientMsgId = "cmsg_fwd_1",
            text = "take a look",
            forward = pending,
            attachments = listOf(noteAtt),
            createdAt = "2026-12-29T10:00:00Z",
            status = MessageSendStatus.SENDING,
        )

        val projected = entry.toChatMessage()
        assertEquals("take a look\n\noriginal body", projected.text)
        assertNull(projected.replyTo)
        assertEquals(true, projected.forwardedFrom?.hasPayload)
        assertEquals("original body", projected.forwardedFrom?.text)
        assertEquals("take a look", projected.forwardedFrom?.comment)
        assertEquals(listOf("src_m1"), projected.forwardedFrom?.mediaIds)
        assertEquals(2, projected.media?.size)

        val parts = resolveForwardedMessageParts(projected)
        assertTrue(parts.isStructured)
        assertEquals(listOf(srcMedia), parts.forwardedMedia)
        assertEquals(1, parts.commentMedia.size)
        assertEquals("note_m1", parts.commentMedia[0].id)

        val encoded = HubJson.encodeToString(PersistedOutboxSnapshot(bots = listOf(entry)))
        val decoded = HubJson.decodeFromString<PersistedOutboxSnapshot>(encoded)
        assertEquals(1, decoded.bots.size)
        assertEquals(pending, decoded.bots[0].forward)
    }

    @Test
    fun mergedForward_pendingOutboxPartsCopyAndNoNestedForward() {
        val img = MessageMedia(id = "med_1", kind = "image", url = "/api/media/med_1", name = "chart.png")
        val m1 = ChatMessage(id = "m1", role = "user", text = "First question", media = listOf(img), createdAt = "2026-12-30T10:00:00Z")
        val m2 = ChatMessage(id = "m2", role = "assistant", text = "Line 1\nLine 2", createdAt = "2026-12-30T10:01:00Z")

        val pending = buildMergedPendingForward("alpha", "Alpha", listOf(m1, m2), youLabel = "You", attachmentFallback = "[Attachment]")
        assertTrue(pending.isMerged)
        assertEquals(listOf("m1", "m2"), pending.messageIds)
        assertEquals(2, pending.items?.size)
        assertEquals(listOf(img), pending.media)

        val noteAtt = OutboxAttachment(mediaId = "med_note", name = "note.txt", mimeType = "text/plain", isImage = false, url = "/api/media/med_note")
        val entry = OutboxBotEntry(
            scope = "profile:local",
            botId = "beta",
            clientMsgId = "cmsg_merged_1",
            text = "Please review",
            forward = pending,
            attachments = listOf(noteAtt),
            createdAt = "2026-12-30T10:05:00Z",
            status = MessageSendStatus.SENDING,
        )
        val projected = entry.toChatMessage()
        assertEquals(true, projected.forwardedFrom?.isMerged)
        assertEquals(2, projected.forwardedFrom?.items?.size)
        val parts = resolveForwardedMessageParts(projected)
        assertTrue(parts.isMerged)
        assertEquals(2, parts.mergedItems.size)
        assertEquals(listOf(img), parts.mergedItems[0].media)
        assertEquals("med_note", parts.commentMedia.single().id)
        assertEquals("Please review", parts.commentText)

        // Settled merged forward card must NOT be forwardable (no nested re-forwarding)
        val settled = projected.copy(id = "msg_settled", sendStatus = null)
        assertFalse(settled.isForwardable)

        // Copy formatting
        assertEquals(
            "You: First question\n\nAlpha:\nLine 1\nLine 2",
            formatSelectedMessagesForCopy(listOf(m1, m2), botName = "Alpha", youLabel = "You"),
        )

        // Multi-select toggle and cap
        val (s1, lim1) = toggleMultiSelectItem(setOf("m1"), "m2", maxCount = 2)
        assertEquals(setOf("m1", "m2"), s1)
        assertFalse(lim1)
        val (s2, lim2) = toggleMultiSelectItem(s1, "m3", maxCount = 2)
        assertEquals(setOf("m1", "m2"), s2)
        assertTrue(lim2)
        val (s3, lim3) = toggleMultiSelectItem(s2, "m1", maxCount = 2)
        assertEquals(setOf("m2"), s3)
        assertFalse(lim3)
    }
}
