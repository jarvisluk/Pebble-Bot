package ai.pebble.android

import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.LiveTurn
import ai.pebble.android.ui.chat.TimelineEntry
import ai.pebble.android.ui.chat.computeReadUserMessageIds
import ai.pebble.android.ui.chat.isLiveTurnAlreadyPersisted
import ai.pebble.android.ui.chat.liveReadStateOf
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.system.measureNanoTime

class ChatStreamRecompositionPerfTest {

    private fun buildTimeline(count: Int): List<TimelineEntry> {
        val out = ArrayList<TimelineEntry>(count)
        for (i in 1..count) {
            val role = if (i % 2 == 1) "user" else "assistant"
            val turn = (i + 1) / 2
            out.add(
                TimelineEntry.Message(
                    ChatMessage(
                        id = "m_$i",
                        botId = "bot1",
                        sessionId = "sess_1",
                        turn = turn,
                        role = role,
                        text = if (role == "user") "Question $turn" else "Answer $turn",
                        createdAt = "2026-12-24T00:00:00Z",
                    ),
                ),
            )
        }
        return out
    }

    @Test
    fun benchmarkIsLiveTurnAlreadyPersistedStreaming() {
        val entries = buildTimeline(200)
        val largeText = "  " + "a".repeat(32_768) + "  "
        val live = LiveTurn(
            turnId = "t_101",
            sessionId = "sess_1",
            turn = 101,
            startedAt = 1_700_000_000_000L,
            interimKind = "prose",
            interimText = largeText,
            text = largeText,
        )
        // Warmup
        repeat(200) {
            assertFalse(isLiveTurnAlreadyPersisted(live, entries))
        }
        val iters = 5_000
        var persistedCount = 0
        val elapsedNs = measureNanoTime {
            repeat(iters) {
                if (isLiveTurnAlreadyPersisted(live, entries)) persistedCount += 1
            }
        }
        assertTrue(persistedCount == 0)
        val perOpUs = elapsedNs / iters / 1_000.0
        println("BENCH isLiveTurnAlreadyPersisted (200 msgs, 32KB live text, $iters iters): total=${elapsedNs / 1_000_000.0}ms, perOp=${"%.3f".format(perOpUs)}us")
    }

    @Test
    fun benchmarkComputeReadUserMessageIds() {
        val entries = buildTimeline(200)
        val live = LiveTurn(
            turnId = "t_101",
            sessionId = "sess_1",
            turn = 101,
            startedAt = 1_700_000_000_000L,
            interimKind = "prose",
            interimText = "Streaming chunk...",
            text = "Streaming chunk...",
        )
        // Warmup
        repeat(200) {
            computeReadUserMessageIds(entries, live)
        }
        val iters = 5_000
        var totalIds = 0
        val elapsedNs = measureNanoTime {
            repeat(iters) {
                totalIds += computeReadUserMessageIds(entries, live).size
            }
        }
        assertTrue(totalIds > 0)
        val perOpUs = elapsedNs / iters / 1_000.0
        println("BENCH computeReadUserMessageIds (200 msgs, $iters iters): total=${elapsedNs / 1_000_000.0}ms, perOp=${"%.3f".format(perOpUs)}us")
    }

    @Test
    fun liveReadStateStableAcrossStreamingChunks() {
        val entries = buildTimeline(10)
        val chunk1 = LiveTurn(turnId = "t_6", sessionId = "sess_1", turn = 6, interimKind = "prose", interimText = "Hello", text = "Hello")
        val chunk2 = chunk1.copy(interimText = "Hello, world! Streaming chunk 2.", text = "Hello, world! Streaming chunk 2.")
        val state1 = liveReadStateOf(chunk1)
        val state2 = liveReadStateOf(chunk2)
        assertEquals(state1, state2)
        assertEquals(computeReadUserMessageIds(entries, chunk1), computeReadUserMessageIds(entries, state2))
    }

    @Test
    fun isLiveTurnAlreadyPersistedDeferredTrimMatchesPersistedAssistant() {
        val entries = listOf(
            TimelineEntry.Message(
                ChatMessage(id = "u1", botId = "b1", sessionId = "s1", turn = 1, role = "user", text = "hi"),
            ),
            TimelineEntry.Message(
                ChatMessage(id = "a1", botId = "b1", sessionId = "s1", turn = 1, role = "assistant", text = "  done  "),
            ),
        )
        val liveMatch = LiveTurn(turnId = "t1", sessionId = "s1", turn = 1, interimKind = "prose", interimText = "done", text = "done")
        val liveDiff = LiveTurn(turnId = "t1", sessionId = "s1", turn = 1, interimKind = "prose", interimText = "still typing", text = "still typing")
        val liveFuture = LiveTurn(turnId = "t2", sessionId = "s1", turn = 2, interimKind = "prose", interimText = "done", text = "done")
        assertTrue(isLiveTurnAlreadyPersisted(liveMatch, entries))
        assertFalse(isLiveTurnAlreadyPersisted(liveDiff, entries))
        assertFalse(isLiveTurnAlreadyPersisted(liveFuture, entries))
    }
}
