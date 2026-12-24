package ai.pebble.android

import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.parseIsoInstant
import ai.pebble.android.data.reduceToolUseEvent
import ai.pebble.android.data.reduceTurnChunkEvent
import ai.pebble.android.ui.chat.compactToolLabel
import ai.pebble.android.ui.chat.orderMessagesForDisplay
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.system.measureNanoTime

class AndroidPerfRound20BenchmarkTest {

    @Test
    fun benchmarkParseIsoInstantCacheHit() {
        val timestamps = (0 until 64).map { i ->
            val hh = (i / 4).toString().padStart(2, '0')
            val mm = ((i % 4) * 15).toString().padStart(2, '0')
            "2026-12-24T$hh:$mm:00Z"
        }
        // Warm cache
        repeat(200) {
            for (ts in timestamps) parseIsoInstant(ts)
        }
        val iters = 50_000
        var sink = 0L
        val ns = measureNanoTime {
            repeat(iters) {
                for (ts in timestamps) {
                    sink += parseIsoInstant(ts)?.epochSecond ?: 0L
                }
            }
        }
        println("[R20 Bench] parseIsoInstant cache hit (64 ts x $iters): ${ns / 1_000_000.0}ms (sink=$sink)")
        assertTrue(sink > 0L)
    }

    @Test
    fun benchmarkParseIsoInstantConcurrent() {
        val timestamps = (0 until 64).map { i ->
            val hh = (i / 4).toString().padStart(2, '0')
            val mm = ((i % 4) * 15).toString().padStart(2, '0')
            "2026-12-24T$hh:$mm:00Z"
        }
        for (ts in timestamps) parseIsoInstant(ts)
        val threads = 4
        val itersPerThread = 50_000
        val ns = measureNanoTime {
            val workers = (0 until threads).map {
                Thread {
                    var localSink = 0L
                    repeat(itersPerThread) {
                        for (ts in timestamps) {
                            localSink += parseIsoInstant(ts)?.epochSecond ?: 0L
                        }
                    }
                    if (localSink == 0L) throw AssertionError("unexpected zero sink")
                }.apply { start() }
            }
            workers.forEach { it.join() }
        }
        println("[R20 Bench] parseIsoInstant 4-thread concurrent ($itersPerThread/t x 64 ts): ${ns / 1_000_000.0}ms")
    }

    @Test
    fun benchmarkCompactToolLabel() {
        val samples = listOf(
            "read_file",
            "bash: go test ./internal/hub",
            "  grep   foo\t\tbar   baz  ",
            "very long tool description with   multiple   spaces that exceeds the forty-eight character footer limit easily",
            "edit_file apps/android/app/src/main/java/ai/pebble/android/ui/chat/LiveTurnCard.kt",
        )
        assertEquals("read_file", compactToolLabel(samples[0]))
        assertEquals("bash: go test ./internal/hub", compactToolLabel(samples[1]))
        assertEquals("grep foo bar baz", compactToolLabel(samples[2]))
        assertEquals(48, compactToolLabel(samples[3]).length)

        repeat(2_000) {
            for (s in samples) compactToolLabel(s)
        }
        val iters = 100_000
        var sink = 0
        val ns = measureNanoTime {
            repeat(iters) {
                for (s in samples) sink += compactToolLabel(s).length
            }
        }
        println("[R20 Bench] compactToolLabel (${samples.size} samples x $iters): ${ns / 1_000_000.0}ms (sink=$sink)")
        assertTrue(sink > 0)
    }

    @Test
    fun benchmarkOrderMessagesForDisplayManyAgentReplies() {
        val messages = ArrayList<ChatMessage>(600)
        for (i in 0 until 200) {
            val turn = i + 1
            messages.add(
                ChatMessage(id = "u_$i", role = "user", turn = turn, sessionId = "s1", text = "Q$i"),
            )
            messages.add(
                ChatMessage(id = "a_$i", role = "assistant", turn = turn, sessionId = "s1", text = "A$i"),
            )
            messages.add(
                ChatMessage(id = "r_$i", role = "agent_reply", turn = turn, sessionId = "s1", text = "R$i", tools = listOf("read_file")),
            )
        }
        repeat(50) { orderMessagesForDisplay(messages) }
        val iters = 2_000
        var sink = 0
        val ns = measureNanoTime {
            repeat(iters) {
                sink += orderMessagesForDisplay(messages).size
            }
        }
        println("[R20 Bench] orderMessagesForDisplay (600 msgs, 200 agent_reply x $iters): ${ns / 1_000_000.0}ms (sink=$sink)")
        assertTrue(sink > 0)
    }

    @Test
    fun benchmarkReduceTurnChunkAndToolUse() {
        val chunkPayload = HubJson.parseToJsonElement(
            """{"turnId":"t1","sessionId":"s1","turn":3,"chunk":"Hello streaming world! ","segmentSeq":1,"interimKind":"prose"}""",
        ).jsonObject
        val toolPayload = HubJson.parseToJsonElement(
            """{"turnId":"t1","sessionId":"s1","turn":3,"seq":1,"tool":"read_file","toolCount":1}""",
        ).jsonObject

        repeat(2_000) {
            val t0 = reduceToolUseEvent(null, toolPayload, 1_700_000_000_000L)
            reduceTurnChunkEvent(t0, chunkPayload, 1_700_000_000_010L)
        }
        val iters = 50_000
        var sink = 0
        val ns = measureNanoTime {
            repeat(iters) {
                val t0 = reduceToolUseEvent(null, toolPayload, 1_700_000_000_000L)
                val t1 = reduceTurnChunkEvent(t0, chunkPayload, 1_700_000_000_010L)
                sink += t1?.text?.length ?: 0
            }
        }
        println("[R20 Bench] reduceToolUse + reduceTurnChunk ($iters iters): ${ns / 1_000_000.0}ms (sink=$sink)")
        assertTrue(sink > 0)
    }
}
