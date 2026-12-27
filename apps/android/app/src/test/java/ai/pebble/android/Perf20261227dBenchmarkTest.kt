package ai.pebble.android

import ai.pebble.android.data.isNoReplyMarker
import ai.pebble.android.ui.chat.MarkdownParser
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.system.measureNanoTime

class Perf20261227dBenchmarkTest {
    private fun medianMs(warmup: Int = 2, runs: Int = 5, block: () -> Unit): Double {
        repeat(warmup) { block() }
        val samples = DoubleArray(runs) {
            measureNanoTime(block) / 1_000_000.0
        }
        samples.sort()
        return samples[runs / 2]
    }

    @Test
    fun sanitizeHtmlUnclosedUnsafeTagsStayLinear() {
        val input = "<script>x ".repeat(2_000) + "safe"
        var out = ""
        val ms = medianMs {
            out = MarkdownParser.sanitizeHtml(input)
        }
        assertTrue(out.endsWith("safe"))
        assertFalse(out.contains("<script>"))
        // Equivalence: properly closed unsafe tag still strips entire element;
        // unclosed <script> does not suppress stripping a closed <style> block; unrelated tags preserved
        val mixed = "<script>open<p>ok</p><style>bad()</style><b>yes</b>"
        assertEquals("open<p>ok</p><b>yes</b>", MarkdownParser.sanitizeHtml(mixed))
        val closedScript = "<p>ok</p><script>bad()</script><b>yes</b>"
        assertEquals("<p>ok</p><b>yes</b>", MarkdownParser.sanitizeHtml(closedScript))
        println("PERF_20261227D sanitize_unclosed_script_2k=%.2fms".format(ms))
    }

    @Test
    fun isNoReplyMarkerZeroAlloc() {
        val longProse = " " + "a".repeat(32_768) + " "
        var hits = 0
        val ms = medianMs(warmup = 5, runs = 7) {
            repeat(500) {
                if (isNoReplyMarker(longProse)) hits += 1
            }
        }
        assertEquals(0, hits)
        assertTrue(isNoReplyMarker("NO_REPLY"))
        assertTrue(isNoReplyMarker("  `*no_reply*`!。 "))
        assertFalse(isNoReplyMarker("NO_REPLY extra"))
        assertFalse(isNoReplyMarker(""))
        println("PERF_20261227D is_no_reply_32k_x500=%.2fms".format(ms))
    }
}
