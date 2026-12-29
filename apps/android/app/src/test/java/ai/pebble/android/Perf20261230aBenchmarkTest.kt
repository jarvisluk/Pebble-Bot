package ai.pebble.android

import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.ForwardedMessageParts
import ai.pebble.android.data.MessageForwardedFrom
import ai.pebble.android.data.MessageMedia
import ai.pebble.android.data.buildForwardPreviewSnippet
import ai.pebble.android.data.deduplicateDurableMessagesByClientMsgId
import ai.pebble.android.data.mergeMessageUpdate
import ai.pebble.android.data.resolveForwardedMessageParts
import ai.pebble.android.ui.chat.matchesForwardTargetQuery
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.system.measureNanoTime

class Perf20261230aBenchmarkTest {

    private fun oldBuildForwardPreviewSnippet(text: String?, maxLen: Int = 220): String {
        val singleLine = (text ?: "")
            .lineSequence()
            .map { it.trim() }
            .filter { it.isNotEmpty() }
            .joinToString(" ")
        return if (singleLine.length > maxLen) singleLine.take(maxLen) + "…" else singleLine
    }

    private fun oldResolveForwardedMessageParts(msg: ChatMessage): ForwardedMessageParts {
        val fwd = msg.forwardedFrom
        if (fwd == null || fwd.hasPayload != true) {
            return ForwardedMessageParts(isStructured = false)
        }
        val forwardedText = fwd.text?.trim().orEmpty()
        val commentText = fwd.comment?.trim().orEmpty()
        val fwdIdSet = fwd.mediaIds.orEmpty().mapNotNullTo(HashSet()) { it.trim().takeIf(String::isNotEmpty) }
        val forwardedMedia = ArrayList<MessageMedia>()
        val commentMedia = ArrayList<MessageMedia>()
        for (item in msg.media.orEmpty()) {
            if (item.id in fwdIdSet) {
                forwardedMedia.add(item)
            } else {
                commentMedia.add(item)
            }
        }
        return ForwardedMessageParts(
            isStructured = true,
            forwardedText = forwardedText,
            forwardedMedia = forwardedMedia,
            commentText = commentText,
            commentMedia = commentMedia,
        )
    }

    @Test
    fun buildForwardPreviewSnippet_matchesReferenceAcrossEdgeCases() {
        val cases = listOf(
            null,
            "",
            "   \n\r\n  ",
            "hello",
            "  hello   world  ",
            "  hello\n\n  world  \n  again  ",
            "abcde",
            "abcde   \n",
            "abcde   f",
            "abcde\nf",
            "a  b  c  d  e  f",
            "12345  67890",
            "first line\r\nsecond line\rthird line",
        )
        for (maxLen in listOf(0, 1, 3, 5, 10, 220)) {
            for (c in cases) {
                assertEquals(
                    "maxLen=$maxLen case=${c?.replace("\n", "\\n")?.replace("\r", "\\r")}",
                    oldBuildForwardPreviewSnippet(c, maxLen),
                    buildForwardPreviewSnippet(c, maxLen),
                )
            }
        }
    }

    @Test
    fun mergeAndDeduplicate_preserveForwardedFromMetadata() {
        val fwd = MessageForwardedFrom(
            botId = "bot_src",
            botName = "SourceBot",
            messageId = "src_1",
            text = "original payload",
            mediaIds = listOf("m1"),
            comment = "my note",
            hasPayload = true,
        )
        val existing = ChatMessage(
            id = "msg_1",
            role = "user",
            text = "my note\n\noriginal payload",
            clientMsgId = "cid_1",
            forwardedFrom = fwd,
        )
        val partialUpdate = ChatMessage(
            id = "msg_1",
            role = "user",
            text = "my note\n\noriginal payload",
            clientMsgId = "cid_1",
            botReadAt = "2026-12-30T00:00:00Z",
            forwardedFrom = null,
        )
        val merged = mergeMessageUpdate(existing, partialUpdate)
        assertEquals(fwd, merged.forwardedFrom)
        assertEquals("2026-12-30T00:00:00Z", merged.botReadAt)

        val canonWithoutFwd = ChatMessage(
            id = "msg_a",
            role = "user",
            text = "my note\n\noriginal payload",
            clientMsgId = "cid_dup",
            forwardedFrom = null,
        )
        val dupWithFwd = ChatMessage(
            id = "msg_b",
            role = "user",
            text = "my note\n\noriginal payload",
            clientMsgId = "cid_dup",
            forwardedFrom = fwd,
        )
        val deduped = deduplicateDurableMessagesByClientMsgId(listOf(canonWithoutFwd, dupWithFwd))
        assertEquals(1, deduped.size)
        assertNotNull(deduped[0].forwardedFrom)
        assertEquals(fwd, deduped[0].forwardedFrom)
    }

    @Test
    fun benchmarkForwardPreviewSnippetOnLongMessage() {
        val longBody = buildString {
            repeat(600) { i ->
                append("  Paragraph line $i with forwarded payload details and markdown **bold** content.  \n")
            }
        }
        val expectedRef = oldBuildForwardPreviewSnippet(longBody, 220)
        repeat(50) {
            oldBuildForwardPreviewSnippet(longBody, 220)
            buildForwardPreviewSnippet(longBody, 220)
        }

        val iterations = 1_500
        var oldLast = ""
        val oldNs = measureNanoTime {
            repeat(iterations) {
                oldLast = oldBuildForwardPreviewSnippet(longBody, 220)
            }
        }
        var newLast = ""
        val newNs = measureNanoTime {
            repeat(iterations) {
                newLast = buildForwardPreviewSnippet(longBody, 220)
            }
        }
        assertEquals(expectedRef, oldLast)
        assertEquals(expectedRef, newLast)
        println(
            "BENCH perf-20261230a buildForwardPreviewSnippet (%d iters, %d chars): old=%.2fms new=%.2fms speedup=%.1fx"
                .format(iterations, longBody.length, oldNs / 1_000_000.0, newNs / 1_000_000.0, oldNs.toDouble() / newNs.coerceAtLeast(1L)),
        )
    }

    @Test
    fun benchmarkResolveForwardedMessageParts() {
        val m1 = MessageMedia(id = "src_img", kind = "image", url = "/api/media/src_img", name = "a.png")
        val m2 = MessageMedia(id = "note_doc", kind = "file", url = "/api/media/note_doc", name = "b.txt")
        val textOnly = ChatMessage(
            id = "f1",
            role = "user",
            text = "note\n\nsource",
            forwardedFrom = MessageForwardedFrom(
                botId = "b1",
                botName = "Alpha",
                messageId = "s1",
                text = "source",
                comment = "note",
                hasPayload = true,
            ),
        )
        val commentMediaOnly = ChatMessage(
            id = "f2",
            role = "user",
            text = "note\n\nsource",
            media = listOf(m2),
            forwardedFrom = MessageForwardedFrom(
                botId = "b1",
                botName = "Alpha",
                messageId = "s2",
                text = "source",
                comment = "note",
                hasPayload = true,
            ),
        )
        val singleFwdMedia = ChatMessage(
            id = "f3",
            role = "user",
            text = "note\n\nsource",
            media = listOf(m1, m2),
            forwardedFrom = MessageForwardedFrom(
                botId = "b1",
                botName = "Alpha",
                messageId = "s3",
                text = "source",
                mediaIds = listOf("src_img"),
                comment = "note",
                hasPayload = true,
            ),
        )
        val msgs = listOf(textOnly, commentMediaOnly, singleFwdMedia)
        repeat(500) {
            for (m in msgs) {
                assertEquals(oldResolveForwardedMessageParts(m), resolveForwardedMessageParts(m))
            }
        }
        val iterations = 25_000
        var oldSink = 0
        val oldNs = measureNanoTime {
            repeat(iterations) {
                for (m in msgs) {
                    val parts = oldResolveForwardedMessageParts(m)
                    oldSink += parts.forwardedMedia.size + parts.commentMedia.size
                }
            }
        }
        var newSink = 0
        val newNs = measureNanoTime {
            repeat(iterations) {
                for (m in msgs) {
                    val parts = resolveForwardedMessageParts(m)
                    newSink += parts.forwardedMedia.size + parts.commentMedia.size
                }
            }
        }
        assertEquals(oldSink, newSink)
        assertTrue(newSink > 0)
        println(
            "BENCH perf-20261230a resolveForwardedMessageParts (%d x 3 msgs): old=%.2fms new=%.2fms speedup=%.2fx"
                .format(iterations, oldNs / 1_000_000.0, newNs / 1_000_000.0, oldNs.toDouble() / newNs.coerceAtLeast(1L)),
        )
    }

    @Test
    fun benchmarkForwardTargetQueryFilter() {
        val bots = List(120) { i ->
            BotStatus(
                id = "bot_$i",
                name = "Assistant $i",
                tag = if (i % 3 == 0) "ops" else "dev",
                description = "Handles automated workflow pipeline step $i across nodes",
            )
        }
        assertTrue(matchesForwardTargetQuery(bots[0], "OPS"))
        assertFalse(matchesForwardTargetQuery(bots[0], "nonexistent_token"))
        val queries = listOf("ops", "pipeline step 11", "missing_target_xyz", "assistant 9")
        val iterations = 1_500
        var oldMatched = 0
        val oldNs = measureNanoTime {
            repeat(iterations) {
                for (q in queries) {
                    for (b in bots) {
                        val hit = "${b.displayName} ${b.id} ${b.tag.orEmpty()} ${b.description.orEmpty()}"
                            .lowercase()
                            .contains(q)
                        if (hit) oldMatched++
                    }
                }
            }
        }
        var newMatched = 0
        val newNs = measureNanoTime {
            repeat(iterations) {
                for (q in queries) {
                    for (b in bots) {
                        if (matchesForwardTargetQuery(b, q)) newMatched++
                    }
                }
            }
        }
        assertEquals(oldMatched, newMatched)
        assertTrue(newMatched > 0)
        println(
            "BENCH perf-20261230a forwardTargetFilter (%d iters x %d queries x %d bots): old=%.2fms new=%.2fms speedup=%.2fx"
                .format(iterations, queries.size, bots.size, oldNs / 1_000_000.0, newNs / 1_000_000.0, oldNs.toDouble() / newNs.coerceAtLeast(1L)),
        )
    }
}
