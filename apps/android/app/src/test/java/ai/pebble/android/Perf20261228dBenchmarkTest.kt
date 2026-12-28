package ai.pebble.android

import ai.pebble.android.ui.chat.MarkdownBlock
import ai.pebble.android.ui.chat.MarkdownParser
import ai.pebble.android.ui.chat.buildInlineMarkdown
import ai.pebble.android.ui.chat.clearInlineMarkdownCache
import ai.pebble.android.ui.theme.PebblePalette
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.system.measureNanoTime

class Perf20261228dBenchmarkTest {
    private val darkPalette = PebblePalette.of(dark = true)

    private fun medianMs(warmup: Int = 3, runs: Int = 7, block: () -> Unit): Double {
        repeat(warmup) { block() }
        val samples = DoubleArray(runs) {
            measureNanoTime(block) / 1_000_000.0
        }
        samples.sort()
        return samples[runs / 2]
    }

    @Test
    fun markdownDetailsLongBlockStreamingAndParse() {
        MarkdownParser.clearCache()
        val bodyLines = buildString {
            repeat(1200) { i ->
                append("log entry line ").append(i).append(": status=ok latency=12ms worker=pool-4\n")
            }
        }
        val detailsDoc = "# Report\n\n<details>\n<summary>Build logs</summary>\n\n" +
            bodyLines +
            "</details>\n\nTrailing summary text "
        val parsed = MarkdownParser.parse(detailsDoc, useCache = true)
        assertTrue(parsed.any { it is MarkdownBlock.Details })
        val detailsBlock = parsed.filterIsInstance<MarkdownBlock.Details>().first()
        assertEquals("Build logs", detailsBlock.summary)
        assertTrue(detailsBlock.body.isNotEmpty())

        // Cold parse (no cache)
        val parseMs = medianMs(warmup = 2, runs = 5) {
            repeat(10) {
                MarkdownParser.clearCache()
                val res = MarkdownParser.parse(detailsDoc, useCache = true)
                assertEquals(parsed.size, res.size)
            }
        }

        // Unclosed <details> during active streaming (worst case: no closing tag yet)
        val unclosedDoc = "# Report\n\n<details>\n<summary>Streaming logs</summary>\n\n" + bodyLines
        val streamUnclosedMs = medianMs(warmup = 2, runs = 5) {
            repeat(10) { i ->
                MarkdownParser.clearCache()
                val cur = unclosedDoc + "tick " + i
                val res = MarkdownParser.parse(cur, useCache = false)
                assertTrue(res.isNotEmpty())
            }
        }

        println("PERF_20261228D md_details_1200lines_parse_x10=%.2fms".format(parseMs))
        println("PERF_20261228D md_details_1200lines_unclosed_stream_x10=%.2fms".format(streamUnclosedMs))
    }

    @Test
    fun markdownLongProseAndTablePipeScan() {
        MarkdownParser.clearCache()
        val doc = buildString {
            repeat(400) { i ->
                append("Paragraph line ").append(i)
                    .append(" with several ordinary words and punctuation, no table pipes here.\n")
            }
            append("\n| colA | colB | colC |\n| :--- | :---: | ---: |\n")
            repeat(50) { i ->
                append("| row").append(i).append(" | val").append(i).append(" | end").append(i).append(" |\n")
            }
        }
        val parsed = MarkdownParser.parse(doc, useCache = true)
        assertTrue(parsed.any { it is MarkdownBlock.Table })
        val table = parsed.filterIsInstance<MarkdownBlock.Table>().first()
        assertEquals(50, table.rows.size)

        val ms = medianMs(warmup = 3, runs = 7) {
            repeat(20) {
                MarkdownParser.clearCache()
                val res = MarkdownParser.parse(doc, useCache = true)
                assertEquals(parsed.size, res.size)
            }
        }
        println("PERF_20261228D md_400lines_table_pipe_x20=%.2fms".format(ms))
    }

    @Test
    fun inlineMarkdownUnclosedOpenAnglesScan() {
        val text = buildString {
            repeat(200) { i ->
                append("foo <bar baz and <qux item_").append(i).append(" ")
            }
            append("final plain tail text without any closing angle bracket at all ".repeat(80))
        }
        clearInlineMarkdownCache()
        var len = 0
        val ms = medianMs(warmup = 3, runs = 7) {
            repeat(20) {
                val res = buildInlineMarkdown(text, darkPalette, darkPalette.text, useCache = false)
                len = res.length
            }
        }
        assertTrue(len > 5000)
        // Ensure valid inline tags still render correctly when '>' exists.
        val valid = buildInlineMarkdown("hello <b>bold</b> and <a href=\"https://example.com\">link</a>", darkPalette, darkPalette.text, useCache = false)
        assertTrue(valid.text.contains("bold"))
        assertTrue(valid.text.contains("link"))
        println("PERF_20261228D inline_md_unclosed_angles_x20=%.2fms".format(ms))
    }
}
