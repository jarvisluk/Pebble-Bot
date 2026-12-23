package ai.pebble.android

import ai.pebble.android.data.ChatHistoryCache
import ai.pebble.android.data.ChatMessage
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Test
import java.nio.file.Files
import kotlin.math.ceil

class ChatHistoryCacheBenchTest {
    private fun pct(sortedMs: List<Double>, p: Double): Double {
        if (sortedMs.isEmpty()) return 0.0
        val idx = (ceil(p / 100.0 * sortedMs.size).toInt() - 1).coerceIn(0, sortedMs.size - 1)
        return sortedMs[idx]
    }

    private fun bench(name: String, iterations: Int, block: () -> Unit) {
        repeat(2) { block() }
        val samples = ArrayList<Double>(iterations)
        repeat(iterations) {
            val t0 = System.nanoTime()
            block()
            samples.add((System.nanoTime() - t0) / 1_000_000.0)
        }
        samples.sort()
        println(
            "BENCH=$name n=$iterations p50=${"%.3f".format(pct(samples, 50.0))}ms " +
                "p95=${"%.3f".format(pct(samples, 95.0))}ms p99=${"%.3f".format(pct(samples, 99.0))}ms"
        )
    }

    private fun makeMessages(count: Int, textBytes: Int): List<ChatMessage> {
        val body = "a".repeat(textBytes)
        return List(count) { i ->
            ChatMessage(
                id = "m-$i",
                role = if (i % 2 == 0) "user" else "assistant",
                text = "msg $i $body",
                createdAt = "2026-12-22T12:00:${(i % 60).toString().padStart(2, '0')}Z",
            )
        }
    }

    @Test fun benchmarkChatHistoryCache() = runBlocking {
        val tmpDir = Files.createTempDirectory("pebble-cache-bench").toFile()
        try {
            val cache = ChatHistoryCache(tmpDir)
            val small200 = makeMessages(200, 200)
            val large200 = makeMessages(200, 12_000) // ~2.4 MB JSON

            cache.writeBot("bench", "small", small200, "\"e-small\"")
            cache.writeBot("bench", "large", large200, "\"e-large\"")
            val largeHit = cache.readBotSync("bench", "large")
            assertNotNull(largeHit)
            assertEquals(200, largeHit!!.messages.size)

            bench("read_small_200", 20) {
                val h = cache.readBotSync("bench", "small")
                assertNotNull(h)
            }
            bench("read_large_200_2.4mb", 12) {
                val h = cache.readBotSync("bench", "large")
                assertNotNull(h)
            }
            bench("write_dedup_large_200", 20) {
                runBlocking { cache.writeBot("bench", "large", large200, "\"e-large\"") }
            }
            var seq = 0
            bench("write_miss_large_200_2.4mb", 8) {
                seq++
                runBlocking { cache.writeBot("bench", "large", large200, "\"e-$seq\"") }
            }
            cache.writeBot("scope4", "b1", small200, "\"e1\"")
            cache.writeBot("scope4", "b2", small200, "\"e2\"")
            cache.writeBot("scope4", "b3", small200, "\"e3\"")
            cache.writeBot("scope4", "b4", small200, "\"e4\"")
            bench("read_scope_4bots_small", 12) {
                runBlocking {
                    val m = cache.readScope("scope4", listOf("b1", "b2", "b3", "b4"))
                    assertEquals(4, m.size)
                }
            }
        } finally {
            tmpDir.deleteRecursively()
        }
    }
}
