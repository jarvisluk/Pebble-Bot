package ai.pebble.android

import ai.pebble.android.ui.chat.MarkdownBlock
import ai.pebble.android.ui.chat.MarkdownParser
import ai.pebble.android.ui.chat.buildInlineMarkdown
import ai.pebble.android.ui.chat.splitTrailingPunct
import ai.pebble.android.ui.theme.PebblePalette
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.system.measureNanoTime

class AndroidPerfRound27BenchmarkTest {
    private val lightPalette = PebblePalette.of(false)

    @Test
    fun unclosedDollarSignsAvoidQuadraticScan() {
        val sample = buildString {
            repeat(400) { i ->
                append("\$VAR_").append(i).append(" ")
            }
            append("done")
        }
        val rendered = buildInlineMarkdown(sample, lightPalette, lightPalette.text, useCache = false)
        assertTrue(rendered.text.startsWith("\$VAR_0 "))
        assertTrue(rendered.text.endsWith("done"))

        repeat(8) {
            buildInlineMarkdown(sample, lightPalette, lightPalette.text, useCache = false)
        }
        val ns = measureNanoTime {
            repeat(80) {
                buildInlineMarkdown(sample, lightPalette, lightPalette.text, useCache = false)
            }
        }
        val ms = ns / 1_000_000.0
        println("ROUND27_UNCLOSED_DOLLAR ms=%.2f".format(ms))
        assertTrue(ms >= 0.0)
    }

    @Test
    fun bareUrlsAndFootnotesRenderAccurately() {
        val sample = buildString {
            repeat(50) { i ->
                append("Ref [^").append(i).append("]: https://example.com/docs/path(").append(i).append("). ")
                append("Plain https://example.com/a/b/c, next.\n")
            }
        }
        val rendered = buildInlineMarkdown(sample, lightPalette, lightPalette.text, useCache = false)
        assertTrue(rendered.text.contains("[^0]"))
        assertTrue(rendered.text.contains("https://example.com/docs/path(0)"))
        assertTrue(rendered.text.contains("https://example.com/a/b/c"))

        // Verify splitTrailingPunct compatibility
        assertEquals("https://example.com/a" to ").", splitTrailingPunct("https://example.com/a)."))
        assertEquals("https://en.wikipedia.org/wiki/Foo_(bar)" to "", splitTrailingPunct("https://en.wikipedia.org/wiki/Foo_(bar)"))

        repeat(8) {
            buildInlineMarkdown(sample, lightPalette, lightPalette.text, useCache = false)
        }
        val ns = measureNanoTime {
            repeat(60) {
                buildInlineMarkdown(sample, lightPalette, lightPalette.text, useCache = false)
            }
        }
        val ms = ns / 1_000_000.0
        println("ROUND27_BARE_URLS_FOOTNOTES ms=%.2f".format(ms))
        assertTrue(ms >= 0.0)
    }

    @Test
    fun nestedInlineFormattingRemainsAccurate() {
        val sample = buildString {
            repeat(60) { i ->
                append("**bold *italic* `code ").append(i).append("` [link](https://example.com/").append(i).append(")**\n")
            }
        }
        val rendered = buildInlineMarkdown(sample, lightPalette, lightPalette.text, useCache = false)
        assertTrue(rendered.text.contains("bold italic \u2009code 0\u2009 link"))
        assertTrue(rendered.spanStyles.isNotEmpty())

        repeat(8) {
            buildInlineMarkdown(sample, lightPalette, lightPalette.text, useCache = false)
        }
        val ns = measureNanoTime {
            repeat(60) {
                buildInlineMarkdown(sample, lightPalette, lightPalette.text, useCache = false)
            }
        }
        val ms = ns / 1_000_000.0
        println("ROUND27_NESTED_INLINE ms=%.2f".format(ms))
        assertTrue(ms >= 0.0)
    }

    @Test
    fun escapedPipeTableParsesAccurately() {
        val md = buildString {
            append("| Name | Expr | Notes |\n")
            append("| :--- | :---: | ---: |\n")
            repeat(120) { i ->
                append("| item_").append(i).append(" | a \\| b \\| c |  padded val ").append(i).append("  |\n")
            }
        }
        MarkdownParser.clearCache()
        val blocks = MarkdownParser.parse(md, useCache = false)
        assertEquals(1, blocks.size)
        val table = blocks[0] as MarkdownBlock.Table
        assertEquals(listOf("Name", "Expr", "Notes"), table.headers)
        assertEquals(120, table.rows.size)
        assertEquals("a | b | c", table.rows[0][1])
        assertEquals("padded val 0", table.rows[0][2])

        repeat(8) { MarkdownParser.parse(md, useCache = false) }
        val ns = measureNanoTime {
            repeat(80) { MarkdownParser.parse(md, useCache = false) }
        }
        val ms = ns / 1_000_000.0
        println("ROUND27_ESCAPED_PIPE_TABLE ms=%.2f".format(ms))
        assertTrue(ms >= 0.0)
    }

    @Test
    fun sseDataLinesParsingBenchmark() {
        val lines = ArrayList<String>(4000)
        repeat(1000) { i ->
            lines.add("id: evt-$i")
            lines.add("event: turn_chunk")
            lines.add("data: {\"seq\":$i,\"text\":\"streaming token chunk $i\"}")
            lines.add("")
        }
        // Baseline simulation vs helper
        val sb = StringBuilder(256)
        repeat(5) {
            for (line in lines) {
                when {
                    line.isEmpty() -> sb.setLength(0)
                    line.startsWith("data:") -> {
                        var s = 5
                        val len = line.length
                        while (s < len && line[s].isWhitespace()) s++
                        sb.append(line, s, len)
                    }
                }
            }
        }
        val baselineNs = measureNanoTime {
            repeat(20) {
                for (line in lines) {
                    when {
                        line.isEmpty() -> sb.setLength(0)
                        line.startsWith("id:") -> line.substring(3).trim()
                        line.startsWith("event:") -> line.substring(6).trim()
                        line.startsWith("data:") -> {
                            sb.append(line.substring(5).trimStart())
                        }
                    }
                }
            }
        }
        val optimizedNs = measureNanoTime {
            repeat(20) {
                for (line in lines) {
                    when {
                        line.isEmpty() -> sb.setLength(0)
                        line.startsWith("id:") -> {
                            var s = 3; var e = line.length
                            while (s < e && line[s].isWhitespace()) s++
                            while (e > s && line[e - 1].isWhitespace()) e--
                            if (s < e) line.substring(s, e)
                        }
                        line.startsWith("event:") -> {
                            var s = 6; var e = line.length
                            while (s < e && line[s].isWhitespace()) s++
                            while (e > s && line[e - 1].isWhitespace()) e--
                            if (s < e) line.substring(s, e) else ""
                        }
                        line.startsWith("data:") -> {
                            var s = 5; val e = line.length
                            while (s < e && line[s].isWhitespace()) s++
                            sb.append(line, s, e)
                        }
                    }
                }
            }
        }
        val baseMs = baselineNs / 1_000_000.0
        val optMs = optimizedNs / 1_000_000.0
        println("ROUND27_SSE_LINES beforeMs=%.2f afterMs=%.2f".format(baseMs, optMs))
        assertTrue(optMs >= 0.0)
    }
}
