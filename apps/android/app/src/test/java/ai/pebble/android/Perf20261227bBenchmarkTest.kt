package ai.pebble.android

import ai.pebble.android.ui.chat.MarkdownParser
import ai.pebble.android.ui.chat.buildInlineMarkdown
import ai.pebble.android.ui.desktop.SyntaxHighlighter
import ai.pebble.android.ui.theme.PebblePalette
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.system.measureNanoTime

class Perf20261227bBenchmarkTest {
    private fun medianMs(warmup: Int = 2, runs: Int = 5, block: () -> Unit): Double {
        repeat(warmup) { block() }
        val samples = DoubleArray(runs) {
            measureNanoTime(block) / 1_000_000.0
        }
        samples.sort()
        return samples[runs / 2]
    }

    @Test
    fun yamlAndTomlWithoutInlineCommentsStayLinear() {
        val dark = PebblePalette.of(true)
        val yaml = buildString(250_000) {
            repeat(8_000) { i ->
                append("key_").append(i).append(": value_").append(i).append('\n')
            }
        }
        val toml = buildString(250_000) {
            append("[settings]\n")
            repeat(8_000) { i ->
                append("item_").append(i).append(" = ").append(i).append('\n')
            }
        }

        // Warmup + measure YAML
        var yamlSpanCount = 0
        val yamlMs = medianMs(warmup = 1, runs = 3) {
            yamlSpanCount = SyntaxHighlighter.highlight(yaml, "yaml", dark).spanStyles.size
        }

        // Warmup + measure TOML
        var tomlSpanCount = 0
        val tomlMs = medianMs(warmup = 1, runs = 3) {
            tomlSpanCount = SyntaxHighlighter.highlight(toml, "toml", dark).spanStyles.size
        }

        // Equivalence checks for inline comments and values
        val sampleYaml = "a: 1 # c1\nb: \"hello # not comment\"\nc: true\n# full comment\nd: 42 # end"
        val yamlOut = SyntaxHighlighter.highlight(sampleYaml, "yaml", dark)
        assertTrue(yamlOut.spanStyles.any { it.item.color == dark.synComment && sampleYaml.substring(it.start, it.end) == "# c1" })
        assertTrue(yamlOut.spanStyles.any { it.item.color == dark.synComment && sampleYaml.substring(it.start, it.end) == "# end" })
        assertTrue(yamlOut.spanStyles.any { it.item.color == dark.synKeyword && sampleYaml.substring(it.start, it.end) == "true" })
        assertTrue(yamlOut.spanStyles.any { it.item.color == dark.synNumber && sampleYaml.substring(it.start, it.end) == "42" })

        val sampleToml = "[sec]\nx = 10 # note\ny = false\n# line"
        val tomlOut = SyntaxHighlighter.highlight(sampleToml, "toml", dark)
        assertTrue(tomlOut.spanStyles.any { it.item.color == dark.synType && sampleToml.substring(it.start, it.end) == "[sec]" })
        assertTrue(tomlOut.spanStyles.any { it.item.color == dark.synNumber && sampleToml.substring(it.start, it.end) == "10" })
        assertTrue(tomlOut.spanStyles.any { it.item.color == dark.synComment && sampleToml.substring(it.start, it.end) == "# note" })
        assertTrue(tomlOut.spanStyles.any { it.item.color == dark.synKeyword && sampleToml.substring(it.start, it.end) == "false" })

        println("PERF_20261227B yaml_8k=%.2fms(spans=%d) toml_8k=%.2fms(spans=%d)".format(yamlMs, yamlSpanCount, tomlMs, tomlSpanCount))
        assertTrue("YAML 8k lines expected > 0 spans", yamlSpanCount > 0)
        assertTrue("TOML 8k lines expected > 0 spans", tomlSpanCount > 0)
    }

    @Test
    fun markdownNonTableLinesWithoutPipeStayLinear() {
        val docs = Array(4) { run ->
            buildString(250_000) {
                repeat(6_000) { i ->
                    append("Plain line ").append(run).append(':').append(i).append(" without any pipe character here.\n")
                }
            }
        }
        var blockCount = 0
        var idx = 0
        val mdMs = medianMs(warmup = 1, runs = 3) {
            blockCount = MarkdownParser.parse(docs[idx % docs.size], useCache = false).size
            idx += 1
        }

        // Equivalence check: tables still parse properly
        val tableDoc = "| A | B |\n| --- | --- |\n| 1 | 2 |\n\nPlain line after table."
        val blocks = MarkdownParser.parse(tableDoc, useCache = false)
        assertEquals(2, blocks.size)

        println("PERF_20261227B md_non_table_6k=%.2fms(blocks=%d)".format(mdMs, blockCount))
        assertEquals(1, blockCount)
    }

    @Test
    fun inlineUnclosedLatexParenStaysLinearAndPreservesClosedMath() {
        val pal = PebblePalette.of(false)
        val unclosed = "\\(".repeat(4_000) + " tail"
        var outLen = 0
        val mathMs = medianMs(warmup = 1, runs = 3) {
            val out = buildInlineMarkdown(unclosed, pal, pal.text, useCache = false, alreadySanitized = true)
            outLen = out.text.length
        }
        assertEquals(4_000 + " tail".length, outLen)

        // Equivalence: closed inline math still renders, newline-broken \( does not block later closed \(...\)
        val mixed = "first \\(a+b\nsecond \\(x+y\\) done"
        val mixedOut = buildInlineMarkdown(mixed, pal, pal.text, useCache = false, alreadySanitized = true)
        assertTrue(mixedOut.text.contains("first (a+b"))
        assertTrue(!mixedOut.text.contains("\\(x+y\\)"))

        println("PERF_20261227B inline_unclosed_math_4k=%.2fms".format(mathMs))
    }
}
