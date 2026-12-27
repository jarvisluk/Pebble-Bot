package ai.pebble.android

import ai.pebble.android.ui.chat.MarkdownParser
import ai.pebble.android.ui.chat.buildInlineMarkdown
import ai.pebble.android.ui.chat.clearInlineMarkdownCache
import ai.pebble.android.ui.desktop.SyntaxHighlighter
import ai.pebble.android.ui.theme.PebblePalette
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.system.measureNanoTime

class Perf20261228cBenchmarkTest {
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
    fun markdownStreamingWithDetailsPreservesStreamCache() {
        MarkdownParser.clearCache()
        val prefix = "# Header\n\nIntro paragraph.\n\n" +
            "<details>\n<summary>Logs</summary>\n\n" +
            "```text\n" + "log line with details content 1234567890\n".repeat(40) + "```\n</details>\n\n"
        val tail = "Streaming paragraph chunk "
        val initDoc = prefix + tail + "0"
        val initBlocks = MarkdownParser.parse(initDoc, useCache = false)
        assertTrue(initBlocks.size >= 3)

        var lastCount = 0
        val ms = medianMs(warmup = 2, runs = 5) {
            val sb = StringBuilder(prefix.length + 4000)
            sb.append(prefix)
            repeat(60) { i ->
                sb.append(tail).append(i).append(' ')
                val blocks = MarkdownParser.parse(sb.toString(), useCache = false)
                lastCount = blocks.size
            }
        }
        assertTrue(lastCount >= 3)
        // Exact repeated streaming frame should hit lastStreamFullBlocks cleanly.
        val repeated = prefix + tail + "final"
        val b1 = MarkdownParser.parse(repeated, useCache = false)
        val b2 = MarkdownParser.parse(repeated, useCache = false)
        assertTrue("Expected O(1) exact-match cache hit for repeated streaming doc with <details>", b1 === b2)
        println("PERF_20261228C md_stream_details_x60=%.2fms".format(ms))
    }

    @Test
    fun inlineMarkdownBacktickAndTagIntrinsicScan() {
        val text = "Plain prose with many words and no backticks until the end. ".repeat(120) +
            "`code_token` and **bold** and <b>tag</b> and `unclosed"
        clearInlineMarkdownCache()
        var len = 0
        val ms = medianMs(warmup = 3, runs = 7) {
            repeat(40) {
                val res = buildInlineMarkdown(text, darkPalette, darkPalette.text, useCache = false)
                len = res.length
            }
        }
        assertTrue(len > 100)
        // Verify equivalence on backtick runs and inline HTML tags.
        val sample = "a ``code`` b `x` c <b>hi</b> d"
        val rendered = buildInlineMarkdown(sample, darkPalette, darkPalette.text, useCache = false)
        assertTrue(rendered.text.contains("code"))
        assertTrue(rendered.text.contains("x"))
        assertTrue(rendered.text.contains("hi"))
        println("PERF_20261228C inline_md_long_x40=%.2fms".format(ms))
    }

    @Test
    fun markdownStreamingNoCrLfTailScan() {
        MarkdownParser.clearCache()
        val stable = "# Title\n\nStable paragraph.\n\n"
        val tail = "Streaming plain text without any carriage returns or html tags whatsoever. ".repeat(200)
        val doc = stable + tail
        MarkdownParser.parse(doc, useCache = false)
        var blockCount = 0
        val ms = medianMs(warmup = 3, runs = 7) {
            repeat(30) { i ->
                val cur = doc + i
                blockCount = MarkdownParser.parse(cur, useCache = false).size
            }
        }
        assertTrue(blockCount >= 2)
        println("PERF_20261228C md_stream_tail_15k_x30=%.2fms".format(ms))
    }

    @Test
    fun syntaxHighlighterLongYamlAndToml() {
        SyntaxHighlighter.clearCache()
        val yaml = buildString {
            repeat(200) { i ->
                append("key_").append(i).append("_with_a_fairly_long_identifier_name")
                append(": \"value_").append(i).append("\" # comment\n")
            }
        }
        var len = 0
        val ms = medianMs(warmup = 3, runs = 7) {
            repeat(15) {
                SyntaxHighlighter.clearCache()
                len = SyntaxHighlighter.highlight(yaml, "yaml", darkPalette).length
            }
        }
        assertEquals(yaml.length, len)
        println("PERF_20261228C syntax_yaml_200lines_x15=%.2fms".format(ms))
    }
}
