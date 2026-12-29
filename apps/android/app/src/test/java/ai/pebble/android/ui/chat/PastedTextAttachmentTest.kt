package ai.pebble.android.ui.chat

import ai.pebble.android.data.MessageMedia
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.LocalTime

class PastedTextAttachmentTest {

    @Test
    fun shouldConvertPastedText_respectsThresholdAndOverflowRules() {
        assertFalse(shouldConvertPastedText("", existingDraftLength = 0))
        assertFalse(shouldConvertPastedText("a".repeat(PASTE_TO_ATTACHMENT_THRESHOLD - 1), existingDraftLength = 0))
        assertTrue(shouldConvertPastedText("a".repeat(PASTE_TO_ATTACHMENT_THRESHOLD), existingDraftLength = 0))

        // Overflow: small paste below PASTE_OVERFLOW_MIN_CHARS stays inline even when draft is long
        assertFalse(shouldConvertPastedText("a".repeat(PASTE_OVERFLOW_MIN_CHARS - 1), existingDraftLength = 5_000))
        assertFalse(shouldConvertPastedText("a".repeat(PASTE_OVERFLOW_MIN_CHARS), existingDraftLength = 3_799))
        assertTrue(shouldConvertPastedText("a".repeat(PASTE_OVERFLOW_MIN_CHARS), existingDraftLength = 3_800))
        assertTrue(shouldConvertPastedText("a".repeat(300), existingDraftLength = 4_500))
    }

    @Test
    fun detectPastedTextFormat_identifiesMarkdownSignals() {
        val yamlDoc = """
            ---
            title: Architecture Plan
            author: Forge
            ---
            Plain paragraph here.
        """.trimIndent()
        assertEquals(PastedTextFormat.MD, detectPastedTextFormat(yamlDoc))

        val fencedCodeDoc = """
            Here is the fix:

            ```kotlin
            fun greet() = println("hi")
            ```
        """.trimIndent()
        assertEquals(PastedTextFormat.MD, detectPastedTextFormat(fencedCodeDoc))

        val unclosedFenceWithLang = """
            ```go
            package main
            func main() {}
        """.trimIndent()
        assertEquals(PastedTextFormat.MD, detectPastedTextFormat(unclosedFenceWithLang))

        val multiHeadingDoc = """
            # Section One
            Some details here.
            ## Section Two
            More details.
        """.trimIndent()
        assertEquals(PastedTextFormat.MD, detectPastedTextFormat(multiHeadingDoc))

        val tableDoc = """
            | Metric | Value |
            | --- | ---: |
            | Latency | 12ms |
        """.trimIndent()
        assertEquals(PastedTextFormat.MD, detectPastedTextFormat(tableDoc))

        val linksDoc = """
            See [Design Spec](https://example.com/spec) and ![Diagram](/assets/arch.png).
        """.trimIndent()
        assertEquals(PastedTextFormat.MD, detectPastedTextFormat(linksDoc))

        val taskAndListDoc = """
            - [x] Remove 8000 char clamp
            - [ ] Add text attachment preview
            - [ ] Run robolectric tests
        """.trimIndent()
        assertEquals(PastedTextFormat.MD, detectPastedTextFormat(taskAndListDoc))

        val headingPlusListDoc = """
            # Release Notes
            - Item one
            - Item two
            - Item three
        """.trimIndent()
        assertEquals(PastedTextFormat.MD, detectPastedTextFormat(headingPlusListDoc))

        val blockquoteAndInlineDoc = """
            > Important note about `ChatComposer`
            > Second line with **bold text** and `TextFieldState`
        """.trimIndent()
        assertEquals(PastedTextFormat.TXT, detectPastedTextFormat(blockquoteAndInlineDoc)) // score = 1 (blockquote) + 1 (inline) = 2 < 3

        val headingPlusQuoteDoc = """
            ## Summary
            > Important note here
        """.trimIndent()
        assertEquals(PastedTextFormat.MD, detectPastedTextFormat(headingPlusQuoteDoc)) // score = 2 + 1 = 3
    }

    @Test
    fun detectPastedTextFormat_negativeGuardsPreferTxtForJsonHtmlXmlLogsAndPlainProse() {
        val plainProse = "This is a long plain text paragraph without any markdown structure. ".repeat(80)
        assertEquals(PastedTextFormat.TXT, detectPastedTextFormat(plainProse))

        val jsonPayload = """
            {
              "title": "# Not actually a markdown doc",
              "body": "See [link](https://example.com)",
              "items": [1, 2, 3]
            }
        """.trimIndent()
        assertEquals(PastedTextFormat.TXT, detectPastedTextFormat(jsonPayload))

        val htmlPayload = """
            <!DOCTYPE html>
            <html>
            <body>
            # heading inside html
            [link](https://example.com)
            </body>
            </html>
        """.trimIndent()
        assertEquals(PastedTextFormat.TXT, detectPastedTextFormat(htmlPayload))

        val xmlPayload = """
            <?xml version="1.0" encoding="UTF-8"?>
            <root><item>[link](https://example.com)</item></root>
        """.trimIndent()
        assertEquals(PastedTextFormat.TXT, detectPastedTextFormat(xmlPayload))

        val logLines = (1..20).joinToString("\n") { i ->
            "2026-12-29 10:00:${String.format("%02d", i)} INFO worker-$i processed request [ref](/api/v1)"
        }
        assertEquals(PastedTextFormat.TXT, detectPastedTextFormat(logLines))

        // Inside a fenced code block, headings/tables/lists should not inflate score beyond the fence itself
        val unclosedPlainFence = """
            ```
            # inside fence
            ## also inside fence
            | a | b |
            | --- | --- |
        """.trimIndent()
        assertEquals(PastedTextFormat.TXT, detectPastedTextFormat(unclosedPlainFence)) // only +2 for single unclosed fence without lang
    }

    @Test
    fun buildPastedTextFileName_usesSanitizedHeadingSlugOrFallbackAndDeduplicates() {
        val t = LocalTime.of(9, 5, 42)
        val mdWithHeading = """
            # **API Design**: `v2` / [Overview](https://example.com) ##
            Body text
        """.trimIndent()
        assertEquals(
            "API-Design-v2-Overview.md",
            buildPastedTextFileName(mdWithHeading, PastedTextFormat.MD, now = t),
        )

        // Long heading is capped at 36 chars without trailing dash
        val longHeading = "# This Is An Extremely Long Markdown Heading Title That Must Be Truncated Cleanly"
        val longName = buildPastedTextFileName(longHeading, PastedTextFormat.MD, now = t)
        assertTrue(longName.endsWith(".md"))
        val stem = longName.removeSuffix(".md")
        assertTrue("Expected stem length <= 36, got ${stem.length}: $stem", stem.length <= 36)
        assertFalse(stem.endsWith("-"))

        // Fallback names
        assertEquals(
            "pasted-note-090542.md",
            buildPastedTextFileName("No heading here\njust body", PastedTextFormat.MD, now = t),
        )
        assertEquals(
            "pasted-text-090542.txt",
            buildPastedTextFileName("# Heading ignored for txt", PastedTextFormat.TXT, now = t),
        )

        // Deduplication (case-insensitive)
        val existing = listOf("pasted-text-090542.txt", "PASTED-TEXT-090542-2.TXT")
        assertEquals(
            "pasted-text-090542-3.txt",
            buildPastedTextFileName("plain", PastedTextFormat.TXT, existingNames = existing, now = t),
        )

        // Heading after YAML frontmatter
        val frontmatterDoc = """
            ---
            title: ignored
            ---

            ## Sprint Plan
            - item 1
        """.trimIndent()
        assertEquals(
            "Sprint-Plan.md",
            buildPastedTextFileName(frontmatterDoc, PastedTextFormat.MD, now = t),
        )
    }

    @Test
    fun countLinesAndCompactCharCountAndPreviewableChecks() {
        assertEquals(0, countTextLines(""))
        assertEquals(1, countTextLines("single line"))
        assertEquals(3, countTextLines("a\nb\nc"))
        assertEquals(3, countTextLines("a\r\nb\r\nc"))

        assertEquals("0", formatCompactCharCount(0))
        assertEquals("850", formatCompactCharCount(850))
        assertEquals("4K", formatCompactCharCount(4_000))
        assertEquals("8.4K", formatCompactCharCount(8_400))
        assertEquals("12K", formatCompactCharCount(12_000))
        assertEquals("125K", formatCompactCharCount(125_000))
        assertEquals("1.5M", formatCompactCharCount(1_500_000))

        assertTrue(isPreviewableTextAttachment("notes.md", "text/markdown"))
        assertTrue(isPreviewableTextAttachment("dump.txt", "text/plain"))
        assertTrue(isPreviewableTextAttachment("data.json", "application/json"))
        assertTrue(isPreviewableTextAttachment("unknown", "text/plain; charset=utf-8"))
        assertFalse(isPreviewableTextAttachment("page.html", "text/html"))
        assertFalse(isPreviewableTextAttachment("icon.svg", "image/svg+xml"))
        assertFalse(isPreviewableTextAttachment("archive.zip", "application/zip"))
        assertFalse(isPreviewableTextAttachment("photo.png", "image/png", isImage = true))

        val mdMedia = MessageMedia(
            id = "med_1.md",
            kind = "file",
            url = "/api/media/med_1.md",
            mimeType = "text/markdown",
            name = "notes.md",
        )
        assertTrue(mdMedia.isPreviewableTextAttachment)
        assertFalse(mdMedia.isHtmlAttachment)

        val htmlMedia = MessageMedia(
            id = "med_2.html",
            kind = "file",
            url = "/api/media/med_2.html",
            mimeType = "text/html",
            name = "demo.html",
        )
        assertFalse(htmlMedia.isPreviewableTextAttachment)
        assertTrue(htmlMedia.isHtmlAttachment)

        val pendingTextMedia = MessageMedia(
            id = "pending_1",
            kind = "file",
            url = "/api/media/pending_1",
            mimeType = "text/plain",
            name = "draft.txt",
        )
        assertFalse(pendingTextMedia.isPreviewableTextAttachment)
    }

    @Test
    fun revertChecksAndDraftMergeAndBoundedMentionScan() {
        val exactMax = "x".repeat(COMPOSER_REVERT_MAX_CHARS)
        assertTrue(canRevertPastedTextToDraft(exactMax, currentDraftLength = 0))
        assertFalse(canRevertPastedTextToDraft(exactMax + "x", currentDraftLength = 0))
        assertFalse(canRevertPastedTextToDraft("x".repeat(5_000), currentDraftLength = 20_000))
        assertTrue(canRevertPastedTextToDraft("x".repeat(4_000), currentDraftLength = 19_998))
        assertFalse(canRevertPastedTextToDraft("", currentDraftLength = 0))

        assertEquals("reverted", mergeRevertedTextIntoDraft("", "reverted"))
        assertEquals("existing", mergeRevertedTextIntoDraft("existing", ""))
        assertEquals("existing\n\nreverted", mergeRevertedTextIntoDraft("existing", "reverted"))
        assertEquals("existing\n\nreverted", mergeRevertedTextIntoDraft("existing\n", "reverted"))
        assertEquals("existing\n\nreverted", mergeRevertedTextIntoDraft("existing\n\n", "reverted"))

        // Bounded mention scan
        assertEquals((0..6) to "forge", findActiveMentionRange("@forge"))
        assertEquals((6..12) to "forge", findActiveMentionRange("hello @forge"))
        assertNull(findActiveMentionRange("email@forge"))
        assertNull(findActiveMentionRange("hello @forge "))
        val farMention = "@" + "a".repeat(MENTION_SCAN_MAX_LOOKBACK + 10)
        assertNull(findActiveMentionRange(farMention))
        val hugePrefixWithTailMention = "x".repeat(20_000) + " @pebble"
        val found = findActiveMentionRange(hugePrefixWithTailMention)
        assertEquals((20_001..20_008) to "pebble", found)
    }
}
