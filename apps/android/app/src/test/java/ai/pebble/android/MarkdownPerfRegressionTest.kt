package ai.pebble.android

import ai.pebble.android.ui.chat.MarkdownParser
import ai.pebble.android.ui.chat.buildInlineMarkdown
import ai.pebble.android.ui.theme.PebblePalette
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.system.measureNanoTime

class MarkdownPerfRegressionTest {
    @Test
    fun unclosedBracketsFootnotesHtmlAndDetailsStayLinear() {
        val pal = PebblePalette.of(false)

        val unclosedBrackets = "[".repeat(4_000) + " tail"
        val bracketNs = measureNanoTime {
            val out = buildInlineMarkdown(unclosedBrackets, pal, pal.text, useCache = false, alreadySanitized = true)
            assertEquals(unclosedBrackets, out.text)
        }
        val bracketMs = bracketNs / 1_000_000.0
        assertTrue("4k unclosed '[' took ${bracketMs}ms (expected < 250ms)", bracketMs < 250.0)

        val unclosedFootnotes = "[^".repeat(2_000) + "\nnext"
        val fnNs = measureNanoTime {
            val out = buildInlineMarkdown(unclosedFootnotes, pal, pal.text, useCache = false, alreadySanitized = true)
            assertEquals(unclosedFootnotes, out.text)
        }
        val fnMs = fnNs / 1_000_000.0
        assertTrue("2k unclosed '[^' took ${fnMs}ms (expected < 250ms)", fnMs < 250.0)

        val unclosedHtml = "<b>".repeat(1_500) + " tail"
        val htmlNs = measureNanoTime {
            val out = buildInlineMarkdown(unclosedHtml, pal, pal.text, useCache = false, alreadySanitized = true)
            assertEquals(unclosedHtml, out.text)
        }
        val htmlMs = htmlNs / 1_000_000.0
        assertTrue("1.5k unclosed '<b>' took ${htmlMs}ms (expected < 250ms)", htmlMs < 250.0)

        val unclosedDetails = "<details><summary>s</summary>\nbody\n".repeat(400)
        val detailsNs = measureNanoTime {
            val blocks = MarkdownParser.parse(unclosedDetails, useCache = false)
            assertTrue(blocks.isNotEmpty())
        }
        val detailsMs = detailsNs / 1_000_000.0
        assertTrue("400x unclosed '<details>' took ${detailsMs}ms (expected < 250ms)", detailsMs < 250.0)

        println(
            "MarkdownPerfRegressionTest: brackets=%.2fms footnotes=%.2fms html=%.2fms details=%.2fms"
                .format(bracketMs, fnMs, htmlMs, detailsMs),
        )
    }

    @Test
    fun validInlineMarkdownStillParses() {
        val pal = PebblePalette.of(false)
        val src = "<b>bold</b> [docs](https://example.com) ref[^1] and ![img](https://example.com/a.png)"
        val out = buildInlineMarkdown(src, pal, pal.text, useCache = false, alreadySanitized = true)
        assertTrue(out.text.contains("bold"))
        assertTrue(out.text.contains("docs"))
        assertTrue(out.text.contains("[1]"))
        assertTrue(out.text.contains("img"))
    }

    @Test
    fun clearCachesPreservesSubsequentParseOutput() {
        val pal = PebblePalette.of(false)
        val doc = "# Heading\n\nSome **bold** and `code`."
        val beforeBlocks = MarkdownParser.parse(doc, useCache = true)
        val beforeInline = buildInlineMarkdown("Some **bold** text", pal, pal.text, useCache = true, alreadySanitized = true)
        MarkdownParser.clearCache()
        ai.pebble.android.ui.chat.clearInlineMarkdownCache()
        ai.pebble.android.ui.chat.clearChatErrorCache()
        ai.pebble.android.ui.desktop.SyntaxHighlighter.clearCache()
        val afterBlocks = MarkdownParser.parse(doc, useCache = true)
        val afterInline = buildInlineMarkdown("Some **bold** text", pal, pal.text, useCache = true, alreadySanitized = true)
        assertEquals(beforeBlocks, afterBlocks)
        assertEquals(beforeInline.text, afterInline.text)
    }

    @Test
    fun streamingExactMatchFastPathAndCrLfCorrectness() {
        val doc = buildString {
            repeat(30) { i ->
                append("## Section $i\n\nParagraph $i with **bold** text and `code`.\n\n")
            }
            append("Streaming tail without newline yet...")
        }
        val first = MarkdownParser.parse(doc, useCache = false)
        assertTrue(first.isNotEmpty())
        val iters = 20_000
        var sink = 0
        val ns = measureNanoTime {
            repeat(iters) {
                sink += MarkdownParser.parse(doc, useCache = false).size
            }
        }
        val ms = ns / 1_000_000.0
        println("MarkdownPerfRegressionTest: streaming exact-match (${doc.length} chars x $iters) = %.3fms (sink=$sink)".format(ms))
        assertEquals(first.size * iters, sink)
        // Verify CRLF appended to tail still normalizes properly
        val withCrLf = doc + "\r\nnext line\r\n"
        val parsedCrLf = MarkdownParser.parse(withCrLf, useCache = false)
        assertTrue(parsedCrLf.isNotEmpty())
        val repeatedCrLf = MarkdownParser.parse(withCrLf, useCache = false)
        assertEquals(parsedCrLf, repeatedCrLf)
    }
}
