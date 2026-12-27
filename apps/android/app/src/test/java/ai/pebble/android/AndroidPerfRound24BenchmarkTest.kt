package ai.pebble.android

import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.LiveTurn
import ai.pebble.android.data.MAX_LIVE_TEXT_CHARS
import ai.pebble.android.data.mergeMessageUpdate
import ai.pebble.android.data.reduceTurnChunkEvent
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.system.measureNanoTime

class AndroidPerfRound24BenchmarkTest {

    @Test
    fun mergeMessageUpdateReturnsIncomingWhenCompleteAndPreservesFallbackWhenPartial() {
        val existing = ChatMessage(
            id = "m1",
            botId = "b1",
            sessionId = "s1",
            turn = 3,
            role = "assistant",
            from = "bot:b1",
            to = "user",
            text = "old body",
            createdAt = "2026-12-25T00:00:00Z",
            durationMs = 1200.0,
            costUsd = 0.01,
            outputTokens = 42,
            contextTokens = 1000,
            cacheReadTokens = 500,
            cacheWriteTokens = 100,
            cacheHitRate = 0.5,
            coldReason = "ttl",
            steered = false,
            botReadAt = "2026-12-25T00:00:01Z",
            originHost = "mac-mini",
        )
        val completeIncoming = existing.copy(text = "updated body", outputTokens = 84)
        val mergedComplete = mergeMessageUpdate(existing, completeIncoming)
        assertEquals(completeIncoming, mergedComplete)

        val partialIncoming = ChatMessage(
            id = "m1",
            role = "assistant",
            text = "partial body",
        )
        val mergedPartial = mergeMessageUpdate(existing, partialIncoming)
        assertEquals("partial body", mergedPartial.text)
        assertEquals("b1", mergedPartial.botId)
        assertEquals("s1", mergedPartial.sessionId)
        assertEquals(3, mergedPartial.turn)
        assertEquals(1200.0, mergedPartial.durationMs)
        assertEquals("2026-12-25T00:00:01Z", mergedPartial.botReadAt)
        assertEquals("mac-mini", mergedPartial.originHost)
    }

    @Test
    fun reduceTurnChunkEventInterimTextCapPreservesHeadWithoutDroppingNearBoundary() {
        val nearCap = "a".repeat(MAX_LIVE_TEXT_CHARS - 5)
        val existing = LiveTurn(
            turnId = "t1",
            sessionId = "s1",
            turn = 1,
            startedAt = 1000L,
            text = nearCap,
            segmentSeq = 2L,
            interimKind = "prose",
            interimText = nearCap,
        )
        val payload = buildJsonObject {
            put("turnId", JsonPrimitive("t1"))
            put("sessionId", JsonPrimitive("s1"))
            put("turn", JsonPrimitive(1))
            put("segmentSeq", JsonPrimitive(2L))
            put("interimKind", JsonPrimitive("prose"))
            put("chunk", JsonPrimitive("1234567890"))
        }
        val next = reduceTurnChunkEvent(existing, payload, nowMs = 2000L)!!
        assertEquals(MAX_LIVE_TEXT_CHARS, next.interimText!!.length)
        assertEquals((nearCap + "1234567890").takeLast(MAX_LIVE_TEXT_CHARS), next.interimText)

        // Second chunk when already at cap must keep sliding the tail (never freeze >64KB streaming).
        val tailPayload = buildJsonObject {
            put("turnId", JsonPrimitive("t1"))
            put("sessionId", JsonPrimitive("s1"))
            put("turn", JsonPrimitive(1))
            put("segmentSeq", JsonPrimitive(2L))
            put("interimKind", JsonPrimitive("prose"))
            put("chunk", JsonPrimitive("TAIL_LIVE"))
        }
        val afterCap = reduceTurnChunkEvent(next, tailPayload, nowMs = 2001L)!!
        assertEquals(MAX_LIVE_TEXT_CHARS, afterCap.interimText!!.length)
        assertEquals((next.interimText + "TAIL_LIVE").takeLast(MAX_LIVE_TEXT_CHARS), afterCap.interimText)
    }

    @Test
    fun benchmarkMergeMessageUpdateAndInterimTextCap() {
        val existing = ChatMessage(
            id = "m1",
            botId = "b1",
            sessionId = "s1",
            turn = 3,
            role = "assistant",
            from = "bot:b1",
            to = "user",
            text = "old body",
            createdAt = "2026-12-25T00:00:00Z",
            durationMs = 1200.0,
            costUsd = 0.01,
            outputTokens = 42,
            contextTokens = 1000,
            cacheReadTokens = 500,
            cacheWriteTokens = 100,
            cacheHitRate = 0.5,
            coldReason = "ttl",
            steered = false,
            botReadAt = "2026-12-25T00:00:01Z",
            originHost = "mac-mini",
        )
        val incoming = existing.copy(text = "updated body", outputTokens = 84)

        val cappedText = "x".repeat(MAX_LIVE_TEXT_CHARS)
        val cappedLiveTurn = LiveTurn(
            turnId = "t-cap",
            sessionId = "s1",
            turn = 1,
            startedAt = 1000L,
            text = cappedText,
            segmentSeq = 2L,
            interimKind = "prose",
            interimText = cappedText,
        )
        val chunkPayload = buildJsonObject {
            put("turnId", JsonPrimitive("t-cap"))
            put("sessionId", JsonPrimitive("s1"))
            put("turn", JsonPrimitive(1))
            put("segmentSeq", JsonPrimitive(2L))
            put("interimKind", JsonPrimitive("prose"))
            put("chunk", JsonPrimitive(" streaming token"))
        }

        // Warmup
        repeat(200) {
            mergeMessageUpdate(existing, incoming)
            reduceTurnChunkEvent(cappedLiveTurn, chunkPayload, nowMs = 2000L)
        }

        val mergeIters = 200_000
        var mergeSink = 0
        val mergeNs = measureNanoTime {
            repeat(mergeIters) {
                mergeSink += mergeMessageUpdate(existing, incoming).outputTokens ?: 0
            }
        }

        val chunkIters = 2_000
        var chunkSink = 0
        val chunkNs = measureNanoTime {
            repeat(chunkIters) {
                val res = reduceTurnChunkEvent(cappedLiveTurn, chunkPayload, nowMs = 2000L)
                chunkSink += res?.interimText?.length ?: 0
            }
        }

        assertTrue(mergeSink > 0)
        assertTrue(chunkSink > 0)
        println(
            "[R24 Bench] mergeMessageUpdate(complete x$mergeIters)=${"%.3f".format(mergeNs / 1_000_000.0)}ms, " +
                "reduceTurnChunkEvent(interim@64K x$chunkIters)=${"%.3f".format(chunkNs / 1_000_000.0)}ms " +
                "(sinks=$mergeSink/$chunkSink)"
        )
    }
}
