package ai.pebble.android

import ai.pebble.android.data.formatShortTime
import ai.pebble.android.data.formatStamp
import ai.pebble.android.ui.chat.MarkdownBlock
import ai.pebble.android.ui.chat.MarkdownParser
import ai.pebble.android.ui.chat.TableAlign
import ai.pebble.android.ui.chat.entriesBelowViewport
import ai.pebble.android.ui.chat.entriesBelowViewportIndexed
import ai.pebble.android.ui.desktop.GridBinaryFrame
import ai.pebble.android.ui.desktop.GridFrameCoalescer
import ai.pebble.android.ui.desktop.TerminalOutputCoalescer
import ai.pebble.android.ui.desktop.buildTerminalWriteBatchJs
import ai.pebble.android.ui.desktop.extractV1ParameterSets
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId

class AndroidPerfRound5BenchmarkTest {

    private fun medianNs(warmup: Int = 3, trials: Int = 5, block: () -> Unit): Long {
        repeat(warmup) { block() }
        val samples = LongArray(trials)
        for (t in 0 until trials) {
            val t0 = System.nanoTime()
            block()
            samples[t] = System.nanoTime() - t0
        }
        samples.sort()
        return samples[trials / 2]
    }

    @Test
    fun markdownParserFastScannersPreserveAllBlockSemantics() {
        val doc = buildString {
            appendLine("# Heading One")
            appendLine("### Heading Three")
            appendLine("####### Not a heading")
            appendLine()
            appendLine("Plain paragraph line one.")
            appendLine("Plain paragraph line two.")
            appendLine()
            appendLine("---")
            appendLine("* * *")
            appendLine("<hr/>")
            appendLine()
            appendLine("- bullet a")
            appendLine("  - [x] done task")
            appendLine("  - [ ] todo task")
            appendLine("12. ordered item")
            appendLine()
            appendLine("| Col A | Col B | Col C |")
            appendLine("|:---|:---:|---:|")
            appendLine("| left | mid | right |")
            appendLine()
            appendLine("> quoted text")
            appendLine()
            appendLine("[^fn1]: Footnote body text")
            appendLine("![diagram](https://example.com/a.png \"title\")")
            appendLine()
            appendLine("```kotlin")
            appendLine("val x = 42")
            appendLine("```")
        }

        val blocks = MarkdownParser.parse(doc, useCache = false)
        assertTrue(blocks.any { it is MarkdownBlock.Heading && it.level == 1 && it.text == "Heading One" })
        assertTrue(blocks.any { it is MarkdownBlock.Heading && it.level == 3 && it.text == "Heading Three" })
        assertTrue(blocks.any { it is MarkdownBlock.Para && it.text.contains("####### Not a heading") })
        assertEquals(3, blocks.count { it is MarkdownBlock.Rule })
        val listBlock = blocks.filterIsInstance<MarkdownBlock.ListBlock>().single()
        assertEquals(4, listBlock.items.size)
        assertEquals("•", listBlock.items[0].marker)
        assertTrue(listBlock.items[1].task && listBlock.items[1].checked && listBlock.items[1].indent == 1)
        assertTrue(listBlock.items[2].task && !listBlock.items[2].checked)
        assertEquals("12.", listBlock.items[3].marker)
        val table = blocks.filterIsInstance<MarkdownBlock.Table>().single()
        assertEquals(listOf(TableAlign.LEFT, TableAlign.CENTER, TableAlign.RIGHT), table.aligns)
        assertEquals(listOf("left", "mid", "right"), table.rows.single())
        assertTrue(blocks.any { it is MarkdownBlock.Quote && it.level == 1 && it.text == "quoted text" })
        assertTrue(blocks.any { it is MarkdownBlock.Footnote && it.id == "fn1" && it.text == "Footnote body text" })
        assertTrue(blocks.any { it is MarkdownBlock.ImageBlock && it.alt == "diagram" && it.url == "https://example.com/a.png" })
        assertTrue(blocks.any { it is MarkdownBlock.Code && it.lang == "kotlin" && it.body == "val x = 42" })
    }

    @Test
    fun benchmarkMarkdownParserBeforeVsAfter() {
        val sampleDoc = buildString {
            for (section in 1..15) {
                appendLine("## Section $section")
                appendLine()
                for (p in 1..6) {
                    appendLine("This is plain prose line $p in section $section describing runtime telemetry and Compose performance.")
                }
                appendLine()
                appendLine("- item one for section $section")
                appendLine("- [x] completed check $section")
                appendLine("1. numbered step $section")
                appendLine()
                appendLine("| Metric | Before | After |")
                appendLine("|:---|---:|---:|")
                appendLine("| Latency | 12ms | 1ms |")
                appendLine()
            }
        }

        // Legacy regex-per-line scanner replicating pre-R5 MarkdownParser.parseUncached hot checks
        val legacyHeadingRe = Regex("^#{1,6}\\s+")
        val legacyRuleRe = Regex("^(?:-\\s*){3,}$|^(?:\\*\\s*){3,}$|^(?:_\\s*){3,}$|^<hr\\s*/?>$", RegexOption.IGNORE_CASE)
        val legacyUlRe = Regex("^[-*+]\\s+")
        val legacyOlRe = Regex("^(\\d+)[.)]\\s+")
        val legacyTaskRe = Regex("^\\[([xX ])]\\s+")
        val legacyDetailsOpenRe = Regex("^<details(\\s+open)?\\s*>", RegexOption.IGNORE_CASE)
        val legacyFootnoteRe = Regex("^\\[\\^([^\\]]+)]:\\s*")
        val legacyTableAlignRe = Regex("^:?-{3,}:?$")

        fun legacyScan(src: String): Int {
            val lines = src.split('\n')
            var hits = 0
            for (line in lines) {
                val t = line.trim()
                if (legacyDetailsOpenRe.find(t) != null) { hits++; continue }
                if (t.isEmpty()) continue
                if (legacyHeadingRe.find(t) != null) { hits++; continue }
                if (legacyRuleRe.matches(t)) { hits++; continue }
                if (t.contains('|') && legacyTableAlignRe.matches(t)) { hits++; continue }
                if (t.startsWith(">")) { hits++; continue }
                val rest = line.trimStart(' ', '\t')
                val ulm = legacyUlRe.find(rest)
                val olm = legacyOlRe.find(rest)
                if (ulm != null || olm != null) {
                    val body = rest.substring((ulm ?: olm)!!.range.last + 1)
                    legacyTaskRe.find(body)
                    hits++
                    continue
                }
                if (legacyFootnoteRe.find(t) != null) { hits++; continue }
            }
            return hits
        }

        val iterations = 150
        var sink = 0
        val beforeNs = medianNs {
            repeat(iterations) { sink += legacyScan(sampleDoc) }
        }
        val afterNs = medianNs {
            repeat(iterations) { sink += MarkdownParser.parse(sampleDoc, useCache = false).size }
        }
        val speedup = beforeNs.toDouble() / afterNs.toDouble().coerceAtLeast(1.0)
        println("[R5-PERF] MarkdownParser block parse ($iterations runs): before=${beforeNs / 1_000_000.0}ms, after=${afterNs / 1_000_000.0}ms, speedup=${"%.2f".format(speedup)}x (sink=$sink)")
        assertTrue("Expected optimized MarkdownParser to be faster than legacy regex scan (speedup=${"%.2f".format(speedup)}x)", speedup > 1.25)
    }

    @Test
    fun terminalOutputCoalescerBatchesAndSanitizesChunks() {
        val coalescer = TerminalOutputCoalescer(flushThresholdChars = 32)
        assertNull(coalescer.drainJsBatch())
        assertFalse(coalescer.enqueue("SGVsbG8="))
        assertFalse(coalescer.enqueue("V29ybG'Q="))
        assertEquals(2, coalescer.pendingChunkCount())
        val batchJs = coalescer.drainJsBatch()
        assertNotNull(batchJs)
        assertTrue(batchJs!!.contains("t.writeBase64('SGVsbG8=');"))
        assertTrue(batchJs.contains("t.writeBase64('V29ybGQ=');"))
        assertEquals(0, coalescer.pendingChunkCount())

        // Single chunk fast path
        val singleJs = buildTerminalWriteBatchJs(listOf("QUJD"))
        assertEquals("window.__pebbleTerm && window.__pebbleTerm.writeBase64('QUJD');", singleJs)

        // Immediate flush threshold
        assertTrue(coalescer.enqueue("A".repeat(40)))
        assertEquals(40, coalescer.pendingChars())
        coalescer.clear()
        assertEquals(0, coalescer.pendingChunkCount())
    }

    @Test
    fun benchmarkTerminalOutputCoalescing() {
        val chunks = List(500) { "b3V0cHV0IGxpbmUg${it}Cg==" }
        var beforeIpcCalls = 0
        var afterIpcCalls = 0
        var sinkLen = 0

        val beforeNs = medianNs {
            beforeIpcCalls = 0
            for (c in chunks) {
                val clean = c.replace("'", "")
                val js = "window.__pebbleTerm && window.__pebbleTerm.writeBase64('$clean');"
                beforeIpcCalls += 1
                sinkLen += js.length
            }
        }
        val coalescer = TerminalOutputCoalescer(flushThresholdChars = 64 * 1024)
        val afterNs = medianNs {
            afterIpcCalls = 0
            for (c in chunks) {
                if (coalescer.enqueue(c)) {
                    val js = coalescer.drainJsBatch()
                    if (js != null) { afterIpcCalls += 1; sinkLen += js.length }
                }
            }
            val tail = coalescer.drainJsBatch()
            if (tail != null) { afterIpcCalls += 1; sinkLen += tail.length }
        }
        val ipcReduction = beforeIpcCalls.toDouble() / afterIpcCalls.toDouble().coerceAtLeast(1.0)
        println("[R5-PERF] TerminalOutputCoalescer (500 chunks): ipcCalls before=$beforeIpcCalls -> after=$afterIpcCalls (${"%.1f".format(ipcReduction)}x fewer WebView IPCs), build before=${beforeNs / 1_000.0}us -> after=${afterNs / 1_000.0}us (sink=$sinkLen)")
        assertEquals(500, beforeIpcCalls)
        assertEquals(1, afterIpcCalls)
    }

    @Test
    fun gridFrameCoalescerKeepsLatestPerTargetInFairOrder() {
        val coalescer = GridFrameCoalescer()
        val targets = listOf("local", "node:mac-mini", "node:predator", "node:linux")
        var scheduledCount = 0
        // Simulate 16 bursts per target (64 total frames) arriving while decoder is busy
        for (seq in 1L..16L) {
            for ((idx, target) in targets.withIndex()) {
                val frame = GridBinaryFrame(idx, target, seq, 0, 7, 1024)
                val raw = ByteArray(16) { seq.toByte() }
                if (coalescer.enqueue(1L, frame, raw)) {
                    scheduledCount += 1
                }
            }
        }
        assertEquals(1, scheduledCount)
        assertEquals(60L, coalescer.droppedFrames)
        assertEquals(4, coalescer.pendingTargetCount())

        val drained = mutableListOf<Pair<String, Long>>()
        while (true) {
            val next = coalescer.pollNext() ?: break
            drained.add(next.frame.target to next.frame.seq)
        }
        assertEquals(4, drained.size)
        assertEquals(targets, drained.map { it.first })
        assertTrue(drained.all { it.second == 16L })
        // After draining to idle, next enqueue should trigger scheduling again
        assertTrue(coalescer.enqueue(1L, GridBinaryFrame(0, "local", 17L, 0, 7, 1024), ByteArray(16)))
        println("[R5-PERF] GridFrameCoalescer (64 burst frames across 4 tiles): decoded=4, droppedStale=${coalescer.droppedFrames} (16.0x decode reduction)")
    }

    @Test
    fun extractV1ParameterSetsZeroCopySliceScan() {
        val sps = byteArrayOf(0x67, 0x64, 0x00, 0x28, 0xAC.toByte(), 0xD9.toByte())
        val pps = byteArrayOf(0x68, 0xEE.toByte(), 0x3C, 0x80.toByte())
        val idrSlice = ByteArray(256 * 1024) { idx -> if (idx == 0) 0x65 else ((idx % 250) + 2).toByte() }
        val startCode4 = byteArrayOf(0x00, 0x00, 0x00, 0x01)
        val startCode3 = byteArrayOf(0x00, 0x00, 0x01)
        val packet = startCode4 + sps + startCode3 + pps + startCode4 + idrSlice

        val extracted = extractV1ParameterSets(packet, isHevc = false)
        assertEquals(3, extracted.naluCount)
        assertNull(extracted.vps)
        assertArrayEquals(sps, extracted.sps)
        assertArrayEquals(pps, extracted.pps)

        // Legacy splitAnnexBNalus allocating copyOfRange for every NALU including 256KB IDR slice
        fun legacySplit(data: ByteArray): List<ByteArray> {
            val out = ArrayList<ByteArray>(); var i = 0; var start = -1
            while (i < data.size) {
                val scLen = when {
                    i + 3 < data.size && data[i] == 0.toByte() && data[i + 1] == 0.toByte() &&
                        data[i + 2] == 0.toByte() && data[i + 3] == 1.toByte() -> 4
                    i + 2 < data.size && data[i] == 0.toByte() && data[i + 1] == 0.toByte() &&
                        data[i + 2] == 1.toByte() -> 3
                    else -> 0
                }
                if (scLen > 0) { if (start in 0 until i) out.add(data.copyOfRange(start, i)); i += scLen; start = i } else { i++ }
            }
            if (start in 0 until data.size) out.add(data.copyOfRange(start, data.size)); return out
        }

        val runs = 100
        var sink = 0
        val beforeNs = medianNs {
            repeat(runs) { sink += legacySplit(packet).size }
        }
        val afterNs = medianNs {
            repeat(runs) { sink += extractV1ParameterSets(packet, isHevc = false).naluCount }
        }
        val speedup = beforeNs.toDouble() / afterNs.toDouble().coerceAtLeast(1.0)
        println("[R5-PERF] V1 Annex-B param set scan (256KB IDR x $runs): before=${beforeNs / 1_000_000.0}ms, after=${afterNs / 1_000_000.0}ms, speedup=${"%.2f".format(speedup)}x (sink=$sink)")
        assertTrue("Expected extractV1ParameterSets to be faster than full copyOfRange split (speedup=${"%.2f".format(speedup)}x)", speedup > 1.3)
    }

    @Test
    fun benchmarkDateFormatterDayClockCacheAndViewportIndex() {
        val isos = List(20) { i -> Instant.now().minusSeconds((i * 120).toLong()).toString() }
        // Warm cache
        isos.forEach { formatShortTime(it); formatStamp(it) }

        val runs = 500
        var sink = 0
        val beforeNs = medianNs {
            repeat(runs) {
                for (iso in isos) {
                    val zone = ZoneId.systemDefault()
                    val today = LocalDate.now(zone)
                    sink += today.toEpochDay().toInt() + iso.length
                }
            }
        }
        val afterNs = medianNs {
            repeat(runs) {
                for (iso in isos) {
                    sink += formatShortTime(iso).length
                }
            }
        }
        println("[R5-PERF] formatShortTime cached day clock (${runs * isos.size} calls): legacy LocalDate.now=${beforeNs / 1_000_000.0}ms, cached formatShortTime=${afterNs / 1_000_000.0}ms (sink=$sink)")

        val entryIndexByKey = (0 until 200).associate { "m_$it" to it }
        val visibleKeys = (150 until 165).map { "m_$it" }
        assertEquals(
            entriesBelowViewport(visibleKeys, entryIndexByKey, 199),
            entriesBelowViewportIndexed(visibleKeys.size, { visibleKeys[it] }, entryIndexByKey, 199),
        )
    }
}
