package ai.pebble.android

import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.LiveTurn
import ai.pebble.android.data.LiveTurnSegment
import ai.pebble.android.data.LiveTurnStep
import ai.pebble.android.data.aggregateToolChips
import ai.pebble.android.data.buildLiveTurnStaticTimeline
import ai.pebble.android.data.buildLiveTurnTimeline
import ai.pebble.android.data.coalesceSseEventBatch
import ai.pebble.android.data.reconcileLiveTurnsFromBots
import ai.pebble.android.data.reduceToolUseEvent
import ai.pebble.android.data.reduceTurnChunkBatch
import ai.pebble.android.data.reduceTurnChunkEvent
import ai.pebble.android.data.resolveLiveTurnTimeline
import ai.pebble.android.ui.chat.MarkdownBlock
import ai.pebble.android.ui.chat.MarkdownParser
import ai.pebble.android.ui.chat.StreamDripPacer
import ai.pebble.android.ui.chat.buildInlineMarkdown
import ai.pebble.android.ui.chat.buildTimelineEntries
import ai.pebble.android.ui.chat.entriesBelowViewport
import ai.pebble.android.ui.chat.findLiveTurnInsertIndex
import ai.pebble.android.ui.chat.isLiveTurnAlreadyPersisted
import ai.pebble.android.ui.chat.shouldFollowHistorySync
import ai.pebble.android.ui.chat.shouldShowJumpToLatest
import ai.pebble.android.ui.theme.PebblePalette
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.Instant

/**
 * Deterministic multi-turn chat & streaming stress benchmark suite.
 *
 * Benchmarks three hot paths on "send -> AI streaming -> commit -> send again":
 *   a) High-frequency SSE chunk & tool ingestion (1,200 turn_chunk + 90 tool_use across 25 turns)
 *   b) 120Hz StreamDripPacer + streaming Markdown parse & inline render prep (300 ticks, ~8KB MD, 60 tools)
 *   c) 500-message multi-turn timeline assembly + LiveTurn insertion + scroll anchor stability
 */
class ChatRoundtripStressBenchTest {

    private fun hasValidUtf16Surrogates(s: String): Boolean {
        var i = 0
        while (i < s.length) {
            val c = s[i]
            if (Character.isHighSurrogate(c)) {
                if (i + 1 >= s.length || !Character.isLowSurrogate(s[i + 1])) return false
                i += 2
            } else if (Character.isLowSurrogate(c)) {
                return false
            } else {
                i += 1
            }
        }
        return true
    }

    private fun medianMs(samplesNs: LongArray): Double {
        val sorted = samplesNs.sortedArray()
        val mid = sorted.size / 2
        val medNs = if (sorted.size % 2 == 1) sorted[mid].toDouble() else (sorted[mid - 1] + sorted[mid]) / 2.0
        return medNs / 1_000_000.0
    }

    private fun buildMixed8KbMarkdownPayload(): String {
        val cjkPhrase = "\u6d41\u5f0f\u6e32\u67d3\u6027\u80fd\u4e0e\u5185\u5b58\u5206\u914d\u5206\u6790"
        val emojiCluster = "\uD83D\uDE80\u2728\uD83C\uDF89\uD83D\uDD27\u2705"
        val sb = StringBuilder(9000)
        sb.append("# Stress Test Report $emojiCluster\n\n")
        sb.append("Overview: **$cjkPhrase** with *emphasis*, `inline_code()`, and math \$E = mc^2 + \\sum_{i=1}^{n} x_i\$.\n\n")

        sb.append("## Metrics Summary\n\n")
        sb.append("| Metric | Before | After | Delta |\n")
        sb.append("| :--- | :---: | ---: | ---: |\n")
        for (row in 1..14) {
            sb.append("| Stage $row ($cjkPhrase) | ${row * 12}.4 ms | ${row * 4}.1 ms | -${65 + (row % 10)}% |\n")
        }
        sb.append("\n")

        sb.append("## Code Block 1: Kotlin Batching\n\n")
        sb.append("```kotlin\n")
        for (i in 1..18) {
            sb.append("fun reduceChunk$i(acc: StringBuilder, delta: String): Int = acc.append(delta).length // $i\n")
        }
        sb.append("```\n\n")

        sb.append("Intermediate prose with a [link](https://example.com/docs/perf) and formula \$\\alpha + \\beta = \\gamma\$ $emojiCluster.\n\n")

        sb.append("## Code Block 2: Go SSE Stream\n\n")
        sb.append("```go\n")
        for (i in 1..18) {
            sb.append("func emitChunk$i(w http.ResponseWriter, s string) { fmt.Fprintf(w, \"data: %s\\n\\n\", s) }\n")
        }
        sb.append("```\n\n")

        sb.append("> Nested analysis: **zero surrogate splits** under 120Hz drip and $cjkPhrase <details> safe text.\n\n")

        sb.append("## Code Block 3: Shell Audit\n\n")
        sb.append("```bash\n")
        for (i in 1..14) {
            sb.append("echo \"step $i: checking frame budget $emojiCluster\" && sleep 0\n")
        }
        sb.append("```\n\n")

        sb.append("### Detailed Checklist\n\n")
        for (i in 1..12) {
            sb.append("- [x] Verified item $i: $cjkPhrase with **bold**, `token_$i`, and https://example.com/item/$i $emojiCluster\n")
        }
        sb.append("\n")

        while (sb.length < 8192) {
            sb.append("Additional streaming paragraph for **8KB benchmark payload** ($cjkPhrase) with math \$\\nabla f(x) = 0\$ and `cacheKey` $emojiCluster.\n\n")
        }
        return sb.toString()
    }

    private fun build60ToolSteps(baseMs: Long): List<LiveTurnStep> {
        val names = listOf("read_file", "grep_search", "edit_file", "bash", "run_tests", "git_diff")
        return List(60) { i ->
            LiveTurnStep(
                seq = (i + 1).toLong(),
                kind = "tool",
                tool = "${names[i % names.size]} apps/android/file_${i % 12}.kt",
                createdAt = baseMs + i * 25L,
                order = (i + 1).toLong(),
            )
        }
    }

    // -------------------------------------------------------------------------
    // (a) High-Frequency SSE Chunk & Tool Ingestion
    //     1,200 turn_chunk + 90 tool_use across 25 consecutive multi-turn rounds
    // -------------------------------------------------------------------------
    @Test
    fun benchA_highFrequencySseChunkAndToolIngestion() {
        val rounds = 25
        val chunksPerRound = 48 // 25 * 48 = 1,200 turn_chunk events
        val toolsPerRound = 3   // plus 15 extra = 90 tool_use events
        val extraToolsTotal = 15
        val baseMs = 1_766_311_200_000L

        data class TurnPayload(
            val turn: Int,
            val turnId: String,
            val startMs: Long,
            val events: List<Pair<String, JsonObject>>,
        )

        val roundPayloads = ArrayList<TurnPayload>(rounds)
        var extraAssigned = 0
        for (r in 1..rounds) {
            val turnId = "s1:$r:${baseMs + r * 10_000L}"
            val tStart = baseMs + r * 10_000L
            val evs = ArrayList<Pair<String, JsonObject>>(chunksPerRound + toolsPerRound + 1)
            val roundTools = toolsPerRound + if (extraAssigned < extraToolsTotal) { extraAssigned += 1; 1 } else 0
            var toolSeq = 0
            val chunkStep = chunksPerRound / (roundTools + 1)
            for (c in 1..chunksPerRound) {
                if (toolSeq < roundTools && c % chunkStep == 0) {
                    toolSeq += 1
                    evs.add(
                        "tool_use" to buildJsonObject {
                            put("botId", "b1")
                            put("turnId", turnId)
                            put("sessionId", "s1")
                            put("turn", r)
                            put("seq", toolSeq)
                            put("order", toolSeq + c)
                            put("tool", "read_file_${toolSeq % 4}")
                            put("toolCount", toolSeq)
                            put("createdAt", tStart + c * 10L)
                        },
                    )
                }
                val chunkText = if (c % 8 == 0) " \uD83D\uDE80\u4e2d\u6587_$c" else " tok_$r.$c"
                evs.add(
                    "turn_chunk" to buildJsonObject {
                        put("botId", "b1")
                        put("turnId", turnId)
                        put("sessionId", "s1")
                        put("turn", r)
                        put("startedAt", tStart)
                        put("segmentSeq", 1L)
                        put("interimKind", "prose")
                        put("chunk", chunkText)
                    },
                )
            }
            roundPayloads.add(TurnPayload(r, turnId, tStart, evs))
        }

        val totalChunks = roundPayloads.sumOf { rp -> rp.events.count { it.first == "turn_chunk" } }
        val totalTools = roundPayloads.sumOf { rp -> rp.events.count { it.first == "tool_use" } }
        assertEquals(1200, totalChunks)
        assertEquals(90, totalTools)

        // Correctness check: stale turn_chunk rejection + optimistic->commit handoff
        val checkLive: LiveTurn? = reduceTurnChunkEvent(
            existing = null,
            p = buildJsonObject {
                put("botId", "b1")
                put("turnId", "s1:5:5000")
                put("sessionId", "s1")
                put("turn", 5)
                put("startedAt", baseMs)
                put("segmentSeq", 1L)
                put("interimKind", "prose")
                put("chunk", "Current turn text")
            },
            nowMs = baseMs,
        )
        val afterStale = reduceTurnChunkEvent(
            existing = checkLive,
            p = buildJsonObject {
                put("botId", "b1")
                put("turnId", "s1:4:4000")
                put("sessionId", "s1")
                put("turn", 4)
                put("startedAt", baseMs - 1000L)
                put("segmentSeq", 1L)
                put("interimKind", "prose")
                put("chunk", "Stale turn text")
            },
            nowMs = baseMs,
        )
        assertEquals("s1:5:5000", afterStale?.turnId)
        assertEquals("Current turn text", afterStale?.text)

        fun runDirectPerEvent(): Int {
            var live: LiveTurn? = null
            var stateWrites = 0
            val liveMap = HashMap<String, LiveTurn>()
            val toolMap = HashMap<String, String>()
            for (rp in roundPayloads) {
                live = null
                for ((ev, obj) in rp.events) {
                    if (ev == "turn_chunk") {
                        val next = reduceTurnChunkEvent(live, obj, rp.startMs)
                        if (next != null && next != live) {
                            live = next
                            liveMap["b1"] = next
                            stateWrites += 1
                        }
                    } else if (ev == "tool_use") {
                        live = reduceToolUseEvent(live, obj, rp.startMs)
                        liveMap["b1"] = live
                        stateWrites += 1
                    }
                }
                assertNotNull(live)
                reconcileLiveTurnsFromBots(liveMap, toolMap, listOf(BotStatus(id = "b1", busy = false, compacting = false)))
                assertFalse("b1" in liveMap)
            }
            return stateWrites
        }

        fun runCoalescedBatch(): Int {
            var live: LiveTurn? = null
            var stateWrites = 0
            val liveMap = HashMap<String, LiveTurn>()
            val toolMap = HashMap<String, String>()
            for (rp in roundPayloads) {
                live = null
                val coalesced = coalesceSseEventBatch(rp.events)
                for ((ev, obj) in coalesced) {
                    if (ev == "turn_chunk") {
                        val next = reduceTurnChunkEvent(live, obj, rp.startMs)
                        if (next != null && next != live) {
                            live = next
                            liveMap["b1"] = next
                            stateWrites += 1
                        }
                    } else if (ev == "tool_use") {
                        live = reduceToolUseEvent(live, obj, rp.startMs)
                        liveMap["b1"] = live
                        stateWrites += 1
                    }
                }
                assertNotNull(live)
                reconcileLiveTurnsFromBots(liveMap, toolMap, listOf(BotStatus(id = "b1", busy = false, compacting = false)))
                assertFalse("b1" in liveMap)
            }
            return stateWrites
        }

        fun runBatchFold(): Int {
            var live: LiveTurn? = null
            var stateWrites = 0
            val liveMap = HashMap<String, LiveTurn>()
            val toolMap = HashMap<String, String>()
            val chunkBuf = ArrayList<JsonObject>(32)
            for (rp in roundPayloads) {
                live = null
                chunkBuf.clear()
                fun flushChunks() {
                    if (chunkBuf.isEmpty()) return
                    val next = reduceTurnChunkBatch(live, chunkBuf, rp.startMs)
                    chunkBuf.clear()
                    if (next != null && next != live) {
                        live = next
                        liveMap["b1"] = next
                        stateWrites += 1
                    }
                }
                for ((ev, obj) in rp.events) {
                    if (ev == "turn_chunk") {
                        chunkBuf.add(obj)
                    } else if (ev == "tool_use") {
                        flushChunks()
                        live = reduceToolUseEvent(live, obj, rp.startMs)
                        liveMap["b1"] = live
                        stateWrites += 1
                    }
                }
                flushChunks()
                assertNotNull(live)
                reconcileLiveTurnsFromBots(liveMap, toolMap, listOf(BotStatus(id = "b1", busy = false, compacting = false)))
                assertFalse("b1" in liveMap)
            }
            return stateWrites
        }

        // Verify direct vs batchFold produce identical final LiveTurn text
        run {
            val rp = roundPayloads.first()
            var directLt: LiveTurn? = null
            var batchLt: LiveTurn? = null
            val buf = ArrayList<JsonObject>(32)
            for ((ev, obj) in rp.events) {
                if (ev == "turn_chunk") {
                    directLt = reduceTurnChunkEvent(directLt, obj, rp.startMs)
                    buf.add(obj)
                } else if (ev == "tool_use") {
                    if (buf.isNotEmpty()) { batchLt = reduceTurnChunkBatch(batchLt, buf, rp.startMs); buf.clear() }
                    directLt = reduceToolUseEvent(directLt, obj, rp.startMs)
                    batchLt = reduceToolUseEvent(batchLt, obj, rp.startMs)
                }
            }
            if (buf.isNotEmpty()) { batchLt = reduceTurnChunkBatch(batchLt, buf, rp.startMs) }
            assertEquals(directLt?.text, batchLt?.text)
            assertEquals(directLt?.interimText, batchLt?.interimText)
            assertEquals(directLt?.steps?.size, batchLt?.steps?.size)
        }

        // Warmup
        repeat(3) {
            runDirectPerEvent()
            runCoalescedBatch()
            runBatchFold()
        }

        val trials = 7
        val directNs = LongArray(trials)
        val batchNs = LongArray(trials)
        val foldNs = LongArray(trials)
        var directWrites = 0
        var batchWrites = 0
        var foldWrites = 0
        for (t in 0 until trials) {
            val t0 = System.nanoTime()
            directWrites = runDirectPerEvent()
            directNs[t] = System.nanoTime() - t0

            val t1 = System.nanoTime()
            batchWrites = runCoalescedBatch()
            batchNs[t] = System.nanoTime() - t1

            val t2 = System.nanoTime()
            foldWrites = runBatchFold()
            foldNs[t] = System.nanoTime() - t2
        }
        val directMs = medianMs(directNs)
        val batchMs = medianMs(batchNs)
        val foldMs = medianMs(foldNs)
        val speedup = if (batchMs > 0.0) directMs / batchMs else 0.0
        val foldSpeedup = if (foldMs > 0.0) directMs / foldMs else 0.0
        println(
            "[StressBench A] 1200 turn_chunk + 90 tool_use (25 turns): " +
                "direct=${"%.2f".format(directMs)}ms (writes=$directWrites), " +
                "coalesced=${"%.2f".format(batchMs)}ms (writes=$batchWrites, ${"%.2f".format(speedup)}x), " +
                "batchFold=${"%.2f".format(foldMs)}ms (writes=$foldWrites, ${"%.2f".format(foldSpeedup)}x)",
        )
        assertTrue(batchWrites < directWrites)
        assertEquals(batchWrites, foldWrites)
    }

    // -------------------------------------------------------------------------
    // (b) 120Hz StreamDripPacer + Streaming Markdown Parsing (300 ticks, 8KB MD, 60 tools)
    // -------------------------------------------------------------------------
    @Test
    fun benchB_120HzDripAndStreamingMarkdownPrep() {
        val fullPayload = buildMixed8KbMarkdownPayload()
        assertTrue("Expected ~8KB markdown payload, got ${fullPayload.length}", fullPayload.length >= 8192)
        val baseMs = 1_766_311_200_000L
        val steps = build60ToolSteps(baseMs)
        val segments = listOf(
            LiveTurnSegment(seq = 1L, kind = "thought", text = "Analyzing trace and benchmark data.", createdAt = baseMs, order = 1L),
            LiveTurnSegment(seq = 2L, kind = "prose", text = "Initial findings ready.", createdAt = baseMs + 500L, order = 65L),
        )
        val palette = PebblePalette.of(dark = false)

        // Build deterministic 300-tick target progression simulating incoming SSE growth + 120Hz drip (8.33ms)
        val ticks = 300
        val dripSnapshots = ArrayList<String>(ticks)
        var displayed = ""
        var brokenSurrogates = 0
        for (i in 1..ticks) {
            val targetLen = StreamDripPacer.snapToCodePointBoundary(
                fullPayload,
                ((i.toLong() * fullPayload.length) / ticks).toInt().coerceAtMost(fullPayload.length),
            )
            val target = if (targetLen == fullPayload.length) fullPayload else fullPayload.substring(0, targetLen)
            displayed = StreamDripPacer.advance(
                displayed = displayed,
                target = target,
                dtMs = 8L,
                reducedMotion = false,
                isStreaming = i < ticks,
            )
            if (!hasValidUtf16Surrogates(displayed)) brokenSurrogates += 1
            dripSnapshots.add(displayed)
        }
        assertEquals("Zero broken UTF-16 surrogates allowed during 120Hz drip", 0, brokenSurrogates)

        // Ensure final full parse produces expected mixed blocks
        val fullBlocks = MarkdownParser.parse(fullPayload, useCache = true)
        assertTrue(fullBlocks.any { it is MarkdownBlock.Heading })
        assertTrue(fullBlocks.any { it is MarkdownBlock.Table })
        assertTrue(fullBlocks.count { it is MarkdownBlock.Code } >= 3)

        fun runStreamingPass(): Triple<Int, Int, Int> {
            var blockTotal = 0
            var inlineChars = 0
            var timelineTotal = 0
            for (i in dripSnapshots.indices) {
                val text = dripSnapshots[i]
                val lt = LiveTurn(
                    turnId = "s1:1:100",
                    sessionId = "s1",
                    turn = 1,
                    startedAt = baseMs,
                    steps = steps,
                    toolCount = steps.size,
                    lastTool = steps.last().tool,
                    text = text,
                    segmentSeq = 3L,
                    interimKind = "prose",
                    interimText = text,
                    interimOrder = 100L,
                    segments = segments,
                )
                val tl = buildLiveTurnTimeline(lt)
                timelineTotal += tl.size
                val chips = aggregateToolChips(steps, lt.tools)
                blockTotal += chips.size

                val blocks = MarkdownParser.parse(text, useCache = false)
                blockTotal += blocks.size
                val lastIdx = blocks.lastIndex
                for (bIdx in blocks.indices) {
                    val b = blocks[bIdx]
                    val cacheInline = bIdx < lastIdx
                    when (b) {
                        is MarkdownBlock.Para -> inlineChars += buildInlineMarkdown(b.text, palette, palette.text, useCache = cacheInline).length
                        is MarkdownBlock.Heading -> inlineChars += buildInlineMarkdown(b.text, palette, palette.text, useCache = cacheInline).length
                        is MarkdownBlock.Quote -> inlineChars += buildInlineMarkdown(b.text, palette, palette.text2, useCache = cacheInline).length
                        is MarkdownBlock.ListBlock -> {
                            for (item in b.items) {
                                inlineChars += buildInlineMarkdown(item.text, palette, palette.text, useCache = cacheInline).length
                            }
                        }
                        is MarkdownBlock.Table -> {
                            for (h in b.headers) inlineChars += buildInlineMarkdown(h, palette, palette.text, useCache = cacheInline).length
                            for (row in b.rows) for (cell in row) inlineChars += buildInlineMarkdown(cell, palette, palette.text, useCache = cacheInline).length
                        }
                        else -> Unit
                    }
                }
            }
            return Triple(blockTotal, inlineChars, timelineTotal)
        }

        // Verify structural static+resolve matches full buildLiveTurnTimeline
        run {
            val sampleLt = LiveTurn(
                turnId = "s1:1:100",
                sessionId = "s1",
                turn = 1,
                startedAt = baseMs,
                steps = steps,
                toolCount = steps.size,
                lastTool = steps.last().tool,
                text = fullPayload,
                segmentSeq = 3L,
                interimKind = "prose",
                interimText = fullPayload,
                interimOrder = 100L,
                segments = segments,
            )
            val fullTl = buildLiveTurnTimeline(sampleLt)
            val staticTl = buildLiveTurnStaticTimeline(sampleLt)
            val fastTl = resolveLiveTurnTimeline(staticTl, sampleLt.interimText, sampleLt.text)
            assertEquals(fullTl.map { it.id }, fastTl.map { it.id })
            assertEquals(fullTl.size, fastTl.size)
        }

        fun runStreamingPassMemoized(): Triple<Int, Int, Int> {
            var blockTotal = 0
            var inlineChars = 0
            var timelineTotal = 0
            val initialLt = LiveTurn(
                turnId = "s1:1:100",
                sessionId = "s1",
                turn = 1,
                startedAt = baseMs,
                steps = steps,
                toolCount = steps.size,
                lastTool = steps.last().tool,
                text = "",
                segmentSeq = 3L,
                interimKind = "prose",
                interimText = "",
                interimOrder = 100L,
                segments = segments,
            )
            val staticTl = buildLiveTurnStaticTimeline(initialLt)
            val chips = aggregateToolChips(steps, initialLt.tools)
            for (i in dripSnapshots.indices) {
                val text = dripSnapshots[i]
                val tl = resolveLiveTurnTimeline(staticTl, text, text)
                timelineTotal += tl.size
                blockTotal += chips.size

                val blocks = MarkdownParser.parse(text, useCache = false)
                blockTotal += blocks.size
                val lastIdx = blocks.lastIndex
                for (bIdx in blocks.indices) {
                    val b = blocks[bIdx]
                    val cacheInline = bIdx < lastIdx
                    when (b) {
                        is MarkdownBlock.Para -> inlineChars += buildInlineMarkdown(b.text, palette, palette.text, useCache = cacheInline, alreadySanitized = true).length
                        is MarkdownBlock.Heading -> inlineChars += buildInlineMarkdown(b.text, palette, palette.text, useCache = cacheInline, alreadySanitized = true).length
                        is MarkdownBlock.Quote -> inlineChars += buildInlineMarkdown(b.text, palette, palette.text2, useCache = cacheInline, alreadySanitized = true).length
                        is MarkdownBlock.ListBlock -> {
                            for (item in b.items) {
                                inlineChars += buildInlineMarkdown(item.text, palette, palette.text, useCache = cacheInline, alreadySanitized = true).length
                            }
                        }
                        is MarkdownBlock.Table -> {
                            for (h in b.headers) inlineChars += buildInlineMarkdown(h, palette, palette.text, useCache = cacheInline, alreadySanitized = true).length
                            for (row in b.rows) for (cell in row) inlineChars += buildInlineMarkdown(cell, palette, palette.text, useCache = cacheInline, alreadySanitized = true).length
                        }
                        else -> Unit
                    }
                }
            }
            return Triple(blockTotal, inlineChars, timelineTotal)
        }

        // Warmup
        runStreamingPass()
        runStreamingPassMemoized()
        val trials = 5
        val samplesNs = LongArray(trials)
        val memoNs = LongArray(trials)
        var lastResult = Triple(0, 0, 0)
        var lastMemoResult = Triple(0, 0, 0)
        for (t in 0 until trials) {
            val t0 = System.nanoTime()
            lastResult = runStreamingPass()
            samplesNs[t] = System.nanoTime() - t0

            val t1 = System.nanoTime()
            lastMemoResult = runStreamingPassMemoized()
            memoNs[t] = System.nanoTime() - t1
        }
        val medMs = medianMs(samplesNs)
        val memoMs = medianMs(memoNs)
        val speedup = if (memoMs > 0.0) medMs / memoMs else 0.0
        println(
            "[StressBench B] 300x 120Hz drip + 8KB MD + 60 tools: " +
                "full=${"%.2f".format(medMs)}ms (${"%.3f".format(medMs / ticks)}ms/tick), " +
                "memoized=${"%.2f".format(memoMs)}ms (${"%.3f".format(memoMs / ticks)}ms/tick, ${"%.2f".format(speedup)}x), " +
                "blocks=${lastResult.first}, inlineChars=${lastResult.second}, timeline=${lastResult.third}",
        )
        assertEquals(lastResult, lastMemoResult)
        assertTrue(lastResult.first > 0 && lastResult.second > 0 && lastResult.third > 0)
    }

    // -------------------------------------------------------------------------
    // (c) 500-Message Multi-Turn Timeline Assembly & Scroll Anchor Stability
    // -------------------------------------------------------------------------
    @Test
    fun benchC_500MessageTimelineAssemblyAndScrollAnchor() {
        val baseEpoch = 1_766_200_000_000L
        val messages = ArrayList<ChatMessage>(500)
        var turn = 0
        for (i in 1..500) {
            val mod = i % 5
            val ts = Instant.ofEpochMilli(baseEpoch + i * 2_500L).toString()
            when (mod) {
                1 -> {
                    turn += 1
                    messages.add(ChatMessage(id = "u_$i", role = "user", sessionId = "s1", turn = turn, text = "User prompt $turn", createdAt = ts))
                }
                2 -> messages.add(ChatMessage(id = "ar_$i", role = "agent_reply", sessionId = "s1", turn = turn, text = "Tool log $turn", tools = listOf("read_file", "edit_file"), createdAt = ts))
                3 -> messages.add(ChatMessage(id = "bo_$i", role = "bot_out", sessionId = "s1", turn = turn, to = "bot:peer1", text = "Delegate $turn", createdAt = ts))
                4 -> messages.add(ChatMessage(id = "bi_$i", role = "bot_in", sessionId = "s1", turn = turn, from = "bot:peer1", text = "Peer reply $turn", createdAt = ts))
                0 -> messages.add(ChatMessage(id = "a_$i", role = "assistant", sessionId = "s1", turn = turn, text = "Assistant answer $turn", durationMs = 450.0, createdAt = ts))
            }
        }
        assertEquals(500, messages.size)

        val liveTurn = LiveTurn(
            turnId = "s1:${turn + 1}:${baseEpoch + 2_000_000L}",
            sessionId = "s1",
            turn = turn + 1,
            startedAt = baseEpoch + 2_000_000L,
            interimKind = "prose",
            interimText = "Streaming turn ${turn + 1}...",
            segmentSeq = 1L,
        )

        fun runAssembly(): Pair<Int, Int> {
            val entries = buildTimelineEntries(messages, showContextStats = false)
            val alreadyPersisted = isLiveTurnAlreadyPersisted(liveTurn, entries)
            val insertIdx = if (!alreadyPersisted) {
                findLiveTurnInsertIndex(
                    entries = entries,
                    sessionId = liveTurn.sessionId,
                    turn = liveTurn.turn,
                    queuedCount = 0,
                    liveStartedAtMs = liveTurn.startedAt,
                )
            } else {
                entries.size
            }
            return entries.size to insertIdx
        }

        // Warmup
        repeat(3) { runAssembly() }

        val trials = 7
        val samplesNs = LongArray(trials)
        var res = 0 to 0
        for (t in 0 until trials) {
            val t0 = System.nanoTime()
            res = runAssembly()
            samplesNs[t] = System.nanoTime() - t0
        }
        val medMs = medianMs(samplesNs)
        println(
            "[StressBench C] 500-msg timeline assembly + LiveTurn insert: " +
                "median=${"%.2f".format(medMs)}ms, entries=${res.first}, insertIdx=${res.second}",
        )
        assertEquals(res.first, res.second)

        // Verify unique keys and scroll anchor stability when user scrolls up
        val entries = buildTimelineEntries(messages, showContextStats = false)
        assertEquals(entries.size, entries.map { it.id }.toSet().size)
        val indexByKey = entries.mapIndexed { idx, e -> e.id to idx }.toMap()
        val midVisible = listOf(entries[200].id, entries[201].id, entries[202].id)
        val below = entriesBelowViewport(midVisible, indexByKey, entries.lastIndex)
        assertTrue("Expected entries below scrolled-up viewport", below > 0)
        assertFalse(shouldFollowHistorySync(hasUserScrolledAway = true, hasTopScrollRequest = false, isSearchJumping = false))
        assertTrue(shouldShowJumpToLatest(entriesBelow = below, newCount = 1))
    }
}
