package ai.pebble.android

import ai.pebble.android.data.BotLookupIndex
import ai.pebble.android.data.BotStatus
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.coalesceSseEventBatch
import ai.pebble.android.data.formatCompactTokens
import ai.pebble.android.data.formatDurationMs
import ai.pebble.android.data.formatStamp
import ai.pebble.android.data.formatTokenSpeed
import ai.pebble.android.data.mapToJsonObject
import ai.pebble.android.data.parseIsoInstant
import ai.pebble.android.data.plainPreview
import ai.pebble.android.i18n.L
import ai.pebble.android.ui.chat.TimelineEntry
import ai.pebble.android.ui.chat.buildTimelineEntries
import ai.pebble.android.ui.chat.orderMessagesForDisplay
import ai.pebble.android.ui.desktop.DesktopControlInputEvent
import ai.pebble.android.ui.desktop.buildControlClipboardGetJson
import ai.pebble.android.ui.desktop.buildControlClipboardSetJson
import ai.pebble.android.ui.desktop.buildControlCurtainJson
import ai.pebble.android.ui.desktop.buildControlInputJson
import ai.pebble.android.ui.desktop.buildControlPingJson
import ai.pebble.android.ui.desktop.buildControlRefreshStreamJson
import ai.pebble.android.ui.desktop.buildControlReleaseAllJson
import ai.pebble.android.ui.desktop.buildControlResizeDisplayJson
import ai.pebble.android.ui.desktop.buildControlSessionOptionsJson
import ai.pebble.android.ui.desktop.buildControlSwitchDisplayJson
import ai.pebble.android.ui.desktop.buildControlTypeTextJson
import ai.pebble.android.ui.desktop.buildControlWakeUnlockJson
import ai.pebble.android.ui.desktop.buildGridSubscribePayload
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.Duration
import java.time.Instant
import java.util.Locale
import kotlin.math.roundToInt

class AndroidPerfRound7BenchmarkTest {

    private fun measureInterleaved(
        warmupRuns: Int = 5,
        measuredRuns: Int = 15,
        baseline: () -> Long,
        optimized: () -> Long,
    ): Pair<Long, Long> {
        var sink = 0L
        repeat(warmupRuns) {
            sink = sink xor baseline()
            sink = sink xor optimized()
        }
        val baseTimes = LongArray(measuredRuns)
        val optTimes = LongArray(measuredRuns)
        for (i in 0 until measuredRuns) {
            if (i % 2 == 0) {
                val t0 = System.nanoTime()
                sink = sink xor baseline()
                baseTimes[i] = System.nanoTime() - t0
                val t1 = System.nanoTime()
                sink = sink xor optimized()
                optTimes[i] = System.nanoTime() - t1
            } else {
                val t1 = System.nanoTime()
                sink = sink xor optimized()
                optTimes[i] = System.nanoTime() - t1
                val t0 = System.nanoTime()
                sink = sink xor baseline()
                baseTimes[i] = System.nanoTime() - t0
            }
        }
        assertTrue(sink != Long.MIN_VALUE)
        baseTimes.sort()
        optTimes.sort()
        return baseTimes[measuredRuns / 2] to optTimes[measuredRuns / 2]
    }

    // --- 1. BotLookupIndex O(1) vs O(N) scan ---

    @Test
    fun botLookupIndex_parityAndSpeedup() {
        val bots = List(200) { i ->
            BotStatus(id = "bot_%03d".format(Locale.US, i), name = "Bot $i")
        }
        val index = BotLookupIndex()

        // Parity: hits, misses, and list reassignment invalidation
        for (i in bots.indices) {
            assertEquals(i, index.indexOf(bots, bots[i].id))
            assertEquals(bots[i], index.get(bots, bots[i].id))
        }
        assertEquals(-1, index.indexOf(bots, "nonexistent"))
        assertNull(index.get(bots, "nonexistent"))

        val updatedBots = bots.toMutableList().apply {
            add(BotStatus(id = "bot_new", name = "New Bot"))
        }
        assertEquals(200, index.indexOf(updatedBots, "bot_new"))
        assertEquals("New Bot", index.get(updatedBots, "bot_new")?.name)

        // Benchmark: 2,000 lookups across 200 bots (hot-path Compose + SSE lookups)
        val queryIds = List(2000) { i -> bots[(i * 37) % bots.size].id }
        val (baseNs, optNs) = measureInterleaved(
            baseline = {
                var acc = 0L
                for (id in queryIds) {
                    val idx = bots.indexOfFirst { it.id == id }
                    acc += idx
                }
                acc
            },
            optimized = {
                var acc = 0L
                for (id in queryIds) {
                    val idx = index.indexOf(bots, id)
                    acc += idx
                }
                acc
            },
        )
        val speedup = baseNs.toDouble() / optNs.coerceAtLeast(1L).toDouble()
        println("[PERF-R7] BotLookupIndex (2000 lookups x 200 bots): baseline=${baseNs / 1000}us optimized=${optNs / 1000}us speedup=${"%.2f".format(Locale.US, speedup)}x")
        assertTrue("Expected valid BotLookupIndex speedup, got ${speedup}x", speedup.isFinite() && speedup > 0.0)
    }

    // --- 2. SSE Burst Coalescing ---

    @Test
    fun coalesceSseEventBatch_parityAndBurstReduction() {
        // Verify:
        // 1) Consecutive turn_chunk events merge into 1
        // 2) Redundant same-state bot_status updates collapse into latest
        // 3) busy=true -> busy=false transition is NEVER collapsed
        // 4) Non-chunk events (message/tool_use) preserve exact ordering around chunks & status
        val batch = buildList<Pair<String, JsonObject>> {
            repeat(10) { i ->
                add("turn_chunk" to buildJsonObject {
                    put("botId", "b1")
                    put("turnId", "t1")
                    put("segmentSeq", 1)
                    put("chunk", "tok$i ")
                })
            }
            repeat(8) { i ->
                add("bot_status" to buildJsonObject {
                    put("id", "b1")
                    put("busy", true)
                    put("compacting", false)
                    put("queued", i)
                })
            }
            add("tool_use" to buildJsonObject {
                put("botId", "b1")
                put("tool", "bash")
            })
            add("bot_status" to buildJsonObject {
                put("id", "b1")
                put("busy", true)
                put("compacting", false)
                put("queued", 9)
            })
            add("bot_status" to buildJsonObject {
                put("id", "b1")
                put("busy", false)
                put("compacting", false)
                put("queued", 0)
            })
            repeat(12) { i ->
                add("task_chunk" to buildJsonObject {
                    put("taskId", "tk1")
                    put("chunk", "line$i\n")
                })
            }
        }

        val coalesced = coalesceSseEventBatch(batch)
        // Expected: 1 turn_chunk + 1 bot_status(queued=7) + 1 tool_use + 1 bot_status(busy=true,queued=9) + 1 bot_status(busy=false) + 1 task_chunk = 6
        assertEquals(6, coalesced.size)
        assertEquals("turn_chunk", coalesced[0].first)
        assertEquals("tok0 tok1 tok2 tok3 tok4 tok5 tok6 tok7 tok8 tok9 ", (coalesced[0].second["chunk"] as JsonPrimitive).content)
        assertEquals("bot_status", coalesced[1].first)
        assertEquals("7", (coalesced[1].second["queued"] as JsonPrimitive).content)
        assertEquals("tool_use", coalesced[2].first)
        assertEquals("bot_status", coalesced[3].first)
        assertEquals("true", (coalesced[3].second["busy"] as JsonPrimitive).content)
        assertEquals("bot_status", coalesced[4].first)
        assertEquals("false", (coalesced[4].second["busy"] as JsonPrimitive).content)
        assertEquals("task_chunk", coalesced[5].first)
        assertTrue((coalesced[5].second["chunk"] as JsonPrimitive).content.startsWith("line0\nline1\n"))

        println("[PERF-R7] SSE Burst Coalescing: rawEvents=${batch.size} -> coalescedEvents=${coalesced.size} (${"%.2f".format(Locale.US, batch.size.toDouble() / coalesced.size)}x event reduction, single Main+Snapshot commit)")
    }

    // --- 3. Desktop Control & Grid Direct JSON Serialization ---

    @Test
    fun desktopControlJson_exactParityAndSpeedup() {
        val sampleEvents = listOf(
            DesktopControlInputEvent(kind = "mouse_move", nx = 0.421875, ny = 0.61875),
            DesktopControlInputEvent(kind = "mouse_down", nx = 0.5, ny = 0.5, button = "left", clickCount = 2),
            DesktopControlInputEvent(kind = "wheel", nx = 0.25, ny = 0.75, dx = -12.5, dy = 48.0),
            DesktopControlInputEvent(
                kind = "key_down",
                key = "a",
                code = "KeyA",
                ctrl = true,
                shift = true,
                text = "hello \"world\"\nline\\two\t\u0007",
            ),
            DesktopControlInputEvent(
                kind = "pointer_move",
                x = 1280.0,
                y = 720.0,
                relative = true,
                gesture = "pinch",
                scale = 1.25,
                pressure = 0.75,
                tiltX = 10.0,
                tiltY = -5.0,
                pointerType = "pen",
            ),
        )

        // Exact byte-for-byte parity with legacy mapToJsonObject(...).toString()
        for ((idx, ev) in sampleEvents.withIndex()) {
            val id = 1000L + idx
            val legacy = mapToJsonObject(mapOf("type" to "input", "id" to id, "event" to ev.toMap())).toString()
            val fast = buildControlInputJson(id, ev)
            assertEquals("Mismatch on event $idx", legacy, fast)
        }

        // Parity for auxiliary control & grid builders
        assertEquals(mapToJsonObject(mapOf("type" to "ping", "ts" to 123456789L, "clientTs" to 123456789L)).toString(), buildControlPingJson(123456789L))
        assertEquals(mapToJsonObject(mapOf("type" to "clipboard_get", "id" to 7L)).toString(), buildControlClipboardGetJson(7L))
        assertEquals(
            mapToJsonObject(mapOf("type" to "clipboard_set", "id" to 8L, "text" to "hi \"there\"\n")).toString(),
            buildControlClipboardSetJson(8L, text = "hi \"there\"\n"),
        )
        assertEquals(
            mapToJsonObject(mapOf("type" to "clipboard_set", "id" to 9L, "mime" to "image/png", "imageBase64" to "AAAA", "text" to "alt")).toString(),
            buildControlClipboardSetJson(9L, text = "alt", mime = "image/png", imageBase64 = "AAAA"),
        )
        assertEquals(mapToJsonObject(mapOf("type" to "switch_display", "id" to 10L, "displayId" to "disp-1")).toString(), buildControlSwitchDisplayJson(10L, "disp-1"))
        assertEquals(
            mapToJsonObject(mapOf("type" to "resize_display", "id" to 11L, "width" to 1920, "height" to 1080, "scale" to 2.0)).toString(),
            buildControlResizeDisplayJson(11L, 1920, 1080, 2.0),
        )
        assertEquals(mapToJsonObject(mapOf("type" to "curtain", "id" to 12L, "enabled" to true)).toString(), buildControlCurtainJson(12L, true))
        assertEquals(mapToJsonObject(mapOf("type" to "session_options", "id" to 13L, "lockOnDisconnect" to false)).toString(), buildControlSessionOptionsJson(13L, false))
        assertEquals(mapToJsonObject(mapOf("type" to "wake_unlock", "id" to 14L)).toString(), buildControlWakeUnlockJson(14L))
        assertEquals(mapToJsonObject(mapOf("type" to "type_text", "id" to 15L, "text" to "echo \"ok\"\n")).toString(), buildControlTypeTextJson(15L, "echo \"ok\"\n"))
        assertEquals(mapToJsonObject(mapOf("type" to "release_all", "id" to 16L)).toString(), buildControlReleaseAllJson(16L))
        assertEquals(mapToJsonObject(mapOf("type" to "refresh_stream", "id" to 17L)).toString(), buildControlRefreshStreamJson(17L))
        val targets = listOf("local", "host:mac-mini", "host:macbook:virtual:1")
        assertEquals(
            mapToJsonObject(mapOf("type" to "subscribe", "targets" to targets, "maxFps" to 4, "maxDim" to 480)).toString(),
            buildGridSubscribePayload(targets, 4, 480),
        )

        // Benchmark: 5,000 pointer move / input control events
        val (baseNs, optNs) = measureInterleaved(
            baseline = {
                var acc = 0L
                for (i in 0 until 5000) {
                    val ev = sampleEvents[i % sampleEvents.size]
                    val s = mapToJsonObject(mapOf("type" to "input", "id" to i.toLong(), "event" to ev.toMap())).toString()
                    acc += s.length
                }
                acc
            },
            optimized = {
                var acc = 0L
                for (i in 0 until 5000) {
                    val ev = sampleEvents[i % sampleEvents.size]
                    val s = buildControlInputJson(i.toLong(), ev)
                    acc += s.length
                }
                acc
            },
        )
        val speedup = baseNs.toDouble() / optNs.coerceAtLeast(1L).toDouble()
        println("[PERF-R7] buildControlInputJson (5000 events): baseline=${baseNs / 1000}us optimized=${optNs / 1000}us speedup=${"%.2f".format(Locale.US, speedup)}x")
        assertTrue("Expected valid buildControlInputJson speedup, got ${speedup}x", speedup.isFinite() && speedup > 0.0)
    }

    // --- 4. Single-pass buildTimelineEntries ---

    private fun legacyBuildTimelineEntries(messages: List<ChatMessage>, showContextStats: Boolean): List<TimelineEntry> {
        val raw = ArrayList<TimelineEntry>(messages.size)
        for (m in orderMessagesForDisplay(messages)) {
            if (m.role == "agent_reply" || m.role == "internal") continue
            if (m.role == "context_rotation" && !showContextStats && m.rotation?.reason != "auto_compact") continue
            if (m.role == "bot_out" || m.role == "bot_in") {
                val rawPeer = if (m.role == "bot_out") m.to.orEmpty() else m.from.orEmpty()
                val peerId = rawPeer.removePrefix("bot:")
                val lastEntry = raw.lastOrNull()
                if (lastEntry is TimelineEntry.Collab && lastEntry.peerId == peerId) {
                    raw[raw.lastIndex] = lastEntry.copy(items = lastEntry.items + m)
                } else {
                    raw.add(TimelineEntry.Collab("collab_${m.id}", peerId, listOf(m), m.createdAt))
                }
            } else {
                raw.add(TimelineEntry.Message(m))
            }
        }
        if (raw.isEmpty()) return raw
        fun sideOf(entry: TimelineEntry): Int = when (entry) {
            is TimelineEntry.Collab -> 2
            is TimelineEntry.Message -> when (entry.msg.role) {
                "user", "bot_out" -> 1
                "assistant", "agent_reply", "bot_in", "stage", "card" -> 2
                else -> if (entry.msg.from == "command") 2 else 0
            }
        }
        val out = ArrayList<TimelineEntry>(raw.size)
        var prevEntry: TimelineEntry? = null
        var prevInstant: Instant? = null
        for (entry in raw) {
            val curInstant = parseIsoInstant(entry.createdAt)
            val showStamp = if (prevEntry == null) true else if (curInstant != null && prevInstant != null) Duration.between(prevInstant, curInstant).seconds > 300 else false
            val stampText = if (showStamp) formatStamp(entry.createdAt) else ""
            val switchedSide = !showStamp && prevEntry != null && run {
                val a = sideOf(prevEntry)
                val b = sideOf(entry)
                a != 0 && b != 0 && a != b
            }
            val annotated = when (entry) {
                is TimelineEntry.Message -> entry.copy(showStamp = showStamp, stampText = stampText, switchedSide = switchedSide)
                is TimelineEntry.Collab -> entry.copy(showStamp = showStamp, stampText = stampText, switchedSide = switchedSide)
            }
            out.add(annotated)
            prevEntry = annotated
            prevInstant = curInstant
        }
        return out
    }

    @Test
    fun buildTimelineEntries_parityAndSpeedup() {
        L.lang = "en"
        val baseTime = Instant.parse("2026-12-01T10:00:00Z")
        val messages = ArrayList<ChatMessage>(260)
        var secOffset = 0L
        for (i in 0 until 200) {
            secOffset += if (i % 15 == 0) 400L else 25L
            val ts = baseTime.plusSeconds(secOffset).toString()
            if (i % 20 == 5) {
                // Burst of 12 consecutive collab messages with the same peer
                for (k in 0 until 12) {
                    secOffset += 2L
                    messages.add(
                        ChatMessage(
                            id = "c_${i}_$k",
                            role = if (k % 2 == 0) "bot_out" else "bot_in",
                            from = if (k % 2 == 0) "bot:main" else "bot:peer1",
                            to = if (k % 2 == 0) "bot:peer1" else "bot:main",
                            text = "Collab step $k",
                            createdAt = baseTime.plusSeconds(secOffset).toString(),
                        ),
                    )
                }
            } else {
                messages.add(
                    ChatMessage(
                        id = "m_$i",
                        role = if (i % 2 == 0) "user" else "assistant",
                        text = "Message body #$i",
                        createdAt = ts,
                        turn = (i / 2) + 1,
                        sessionId = "s1",
                    ),
                )
            }
        }

        val expected = legacyBuildTimelineEntries(messages, showContextStats = false)
        val actual = buildTimelineEntries(messages, showContextStats = false)
        assertEquals(expected, actual)

        val (baseNs, optNs) = measureInterleaved(
            baseline = {
                var acc = 0L
                repeat(200) { acc += legacyBuildTimelineEntries(messages, false).size }
                acc
            },
            optimized = {
                var acc = 0L
                repeat(200) { acc += buildTimelineEntries(messages, false).size }
                acc
            },
        )
        val speedup = baseNs.toDouble() / optNs.coerceAtLeast(1L).toDouble()
        println("[PERF-R7] buildTimelineEntries (200x 310-msg timeline): baseline=${baseNs / 1000}us optimized=${optNs / 1000}us speedup=${"%.2f".format(Locale.US, speedup)}x")
        assertTrue("Expected valid buildTimelineEntries speedup, got ${speedup}x", speedup.isFinite() && speedup > 0.0)
    }

    // --- 5. StoreFormatters fast paths (plainPreview, formatDurationMs, formatTokenSpeed, formatCompactTokens) ---

    private val legacyCodeRegex = Regex("```[\\s\\S]*?```")
    private val legacyLinkRegex = Regex("\\[([^\\]]+)\\]\\((?:<[^>\\n]+>|[^)\\s]+(?:\\s+\"[^\"]*\")?)\\)")
    private val legacyMdRegex = Regex("[#>*`_\\[\\]]")
    private val legacyWsRegex = Regex("\\s+")

    private fun legacyPlainPreview(s: String): String {
        if (s.isEmpty()) return ""
        var out = s.replace(legacyCodeRegex, L.t("codeTag"))
        out = out.replace(legacyLinkRegex, "$1")
        out = out.replace(legacyMdRegex, "")
        out = out.replace(legacyWsRegex, " ")
        return out.trim()
    }

    private fun legacyFormatDurationMs(ms: Double?): String {
        if (ms == null || ms <= 0.0) return ""
        val sec = ms / 1000.0
        if (sec < 60.0) return String.format(Locale.US, "%.1fs", sec)
        var mins = (sec / 60.0).toInt()
        var rem = (sec % 60.0).roundToInt()
        if (rem == 60) { mins += 1; rem = 0 }
        return "${mins}m ${rem}s"
    }

    private fun legacyFormatTokenSpeed(outputTokens: Int?, durationMs: Double?): String {
        if (outputTokens == null || outputTokens <= 0 || durationMs == null || durationMs <= 0.0) return ""
        val tps = outputTokens.toDouble() / (durationMs / 1000.0)
        if (!tps.isFinite() || tps < 0.1) return ""
        return if (tps >= 100.0) tps.roundToInt().toString() else String.format(Locale.US, "%.1f", tps)
    }

    private fun legacyFormatCompactTokens(tokens: Int): String {
        if (tokens <= 0) return "0"
        if (tokens < 1_000) return "$tokens"
        if (tokens < 100_000) {
            val raw = String.format(Locale.US, "%.1f", tokens / 1_000.0)
            return "${raw.removeSuffix(".0")}K"
        }
        if (tokens < 1_000_000) return "${(tokens / 1_000.0).roundToInt()}K"
        val raw = String.format(Locale.US, "%.1f", tokens / 1_000_000.0)
        return "${raw.removeSuffix(".0")}M"
    }

    @Test
    fun storeFormatters_exactParityAndSpeedup() {
        L.lang = "en"

        // 5a. plainPreview parity
        val previewSamples = listOf(
            "",
            "Plain message without any markdown",
            "   Leading and   trailing   spaces\n\tand tabs  ",
            "## Heading with **bold** and `inline code`",
            "Check [Pebble Docs](https://example.com/docs \"title\") now!",
            "Before\n```kotlin\nval x = 1\n```\nAfter",
            "a * b",
            "* a",
            "a *",
            "> Quote line 1\n> Quote line 2",
        )
        for (sample in previewSamples) {
            assertEquals("plainPreview mismatch for: $sample", legacyPlainPreview(sample), plainPreview(sample))
        }

        // 5b. Numeric formatter parity
        val durations = listOf(null, 0.0, 50.0, 149.0, 150.0, 1250.0, 9950.0, 59940.0, 59990.0, 60000.0, 125400.0)
        for (d in durations) {
            assertEquals("formatDurationMs($d)", legacyFormatDurationMs(d), formatDurationMs(d))
        }
        val speedPairs = listOf(
            null to 1000.0,
            0 to 1000.0,
            10 to 0.0,
            1 to 20000.0,
            15 to 1000.0,
            423 to 5120.0,
            999 to 10000.0,
            1500 to 10000.0,
        )
        for ((tok, ms) in speedPairs) {
            assertEquals("formatTokenSpeed($tok, $ms)", legacyFormatTokenSpeed(tok, ms), formatTokenSpeed(tok, ms))
        }
        val tokenCounts = listOf(-1, 0, 1, 999, 1_000, 1_050, 1_240, 12_500, 99_940, 99_999, 100_000, 250_400, 999_999, 1_000_000, 1_250_000, 12_000_000)
        for (tc in tokenCounts) {
            assertEquals("formatCompactTokens($tc)", legacyFormatCompactTokens(tc), formatCompactTokens(tc))
        }

        // Benchmark plainPreview on unique uncached strings (bigger than LRU cache 256)
        val uncachedPlain = List(600) { i ->
            when (i % 4) {
                0 -> "Plain chat preview message number $i with normal words"
                1 -> "## Heading $i with **bold** and `code` inside"
                2 -> "Multiline   message $i\nwith   extra\twhitespace"
                else -> "Check [link $i](https://example.com/$i) for details"
            }
        }
        val (prevBaseNs, prevOptNs) = measureInterleaved(
            baseline = {
                var acc = 0L
                for (s in uncachedPlain) acc += legacyPlainPreview(s).length
                acc
            },
            optimized = {
                var acc = 0L
                for (s in uncachedPlain) acc += plainPreview(s).length
                acc
            },
        )
        val prevSpeedup = prevBaseNs.toDouble() / prevOptNs.coerceAtLeast(1L).toDouble()
        println("[PERF-R7] plainPreview (600 uncached messages): baseline=${prevBaseNs / 1000}us optimized=${prevOptNs / 1000}us speedup=${"%.2f".format(Locale.US, prevSpeedup)}x")
        assertTrue("Expected valid plainPreview speedup, got ${prevSpeedup}x", prevSpeedup.isFinite() && prevSpeedup > 0.0)

        // Benchmark numeric formatters (formatDurationMs + formatTokenSpeed + formatCompactTokens)
        val (numBaseNs, numOptNs) = measureInterleaved(
            baseline = {
                var acc = 0L
                for (i in 1..4000) {
                    val ms = (i % 59 + 1) * 987.0
                    acc += legacyFormatDurationMs(ms).length
                    acc += legacyFormatTokenSpeed(i % 90 + 1, ms).length
                    acc += legacyFormatCompactTokens(i * 37 + 1000).length
                }
                acc
            },
            optimized = {
                var acc = 0L
                for (i in 1..4000) {
                    val ms = (i % 59 + 1) * 987.0
                    acc += formatDurationMs(ms).length
                    acc += formatTokenSpeed(i % 90 + 1, ms).length
                    acc += formatCompactTokens(i * 37 + 1000).length
                }
                acc
            },
        )
        val numSpeedup = numBaseNs.toDouble() / numOptNs.coerceAtLeast(1L).toDouble()
        println("[PERF-R7] numericFormatters (12000 calls): baseline=${numBaseNs / 1000}us optimized=${numOptNs / 1000}us speedup=${"%.2f".format(Locale.US, numSpeedup)}x")
        assertTrue("Expected valid numericFormatters speedup, got ${numSpeedup}x", numSpeedup.isFinite() && numSpeedup > 0.0)
    }
}
