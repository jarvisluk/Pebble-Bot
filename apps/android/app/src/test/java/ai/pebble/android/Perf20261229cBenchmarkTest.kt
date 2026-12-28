package ai.pebble.android

import ai.pebble.android.data.BotTaskEvent
import ai.pebble.android.data.DeferredWakeup
import ai.pebble.android.data.filterPendingWakeups
import ai.pebble.android.data.insertBySeqOrdered
import ai.pebble.android.ui.desktop.DesktopControlClient
import ai.pebble.android.ui.desktop.DesktopControlInputEvent
import ai.pebble.android.ui.desktop.DesktopControlMessage
import ai.pebble.android.ui.desktop.normalizeAsciiLowerTrimmed
import ai.pebble.android.ui.desktop.tryParseHotControlMessage
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.system.measureNanoTime

class Perf20261229cBenchmarkTest {

    private fun sampleTaskEvents(count: Int): List<BotTaskEvent> =
        List(count) { i ->
            BotTaskEvent(
                seq = (i + 1).toLong(),
                taskId = "task_1",
                botId = "bot_1",
                eventType = "tool_use",
            )
        }

    @Test
    fun benchmarkInsertBySeqOrderedDuplicateNoOp() {
        val existing = sampleTaskEvents(64)
        val duplicate = existing[32]
        val iters = 50_000

        repeat(2_000) {
            insertBySeqOrdered(existing, duplicate, replaceOnDuplicate = true) { it.seq }
        }

        var sink = 0
        val ns = measureNanoTime {
            repeat(iters) {
                val out = insertBySeqOrdered(existing, duplicate, replaceOnDuplicate = true) { it.seq }
                sink += out.size
            }
        }
        val sameRef = insertBySeqOrdered(existing, duplicate, replaceOnDuplicate = true) { it.seq } === existing
        println("PERF20261229C insertBySeqOrdered_dup: ${ns / 1_000_000.0} ms (${ns / iters} ns/op) sameRef=$sameRef sink=$sink")
        assertTrue(sink > 0)
    }

    @Test
    fun benchmarkPendingMoveActionForDiscrete() {
        val events = arrayOf(
            DesktopControlInputEvent(kind = "down", nx = 0.5, ny = 0.5, button = "left"),
            DesktopControlInputEvent(kind = "up", nx = 0.5, ny = 0.5, button = "left"),
            DesktopControlInputEvent(kind = "key_down", key = "a", code = "KeyA"),
            DesktopControlInputEvent(kind = "wheel", dx = 0.0, dy = -12.0),
        )
        val iters = 100_000

        repeat(5_000) { i ->
            DesktopControlClient.pendingMoveActionForDiscrete(events[i and 3])
        }

        var sink = 0
        val ns = measureNanoTime {
            repeat(iters) { i ->
                val act = DesktopControlClient.pendingMoveActionForDiscrete(events[i and 3])
                sink += act.ordinal
            }
        }
        println("PERF20261229C pendingMoveActionForDiscrete: ${ns / 1_000_000.0} ms (${ns / iters} ns/op) sink=$sink")
        assertTrue(sink > 0)
    }

    @Test
    fun benchmarkTryParseCursorShapeHotPath() {
        val payloads = arrayOf(
            """{"type":"cursor_shape","shape":"default"}""",
            """{"type":"cursor_shape","shape":"pointer"}""",
            """{"type":"cursor_shape","shape":"text"}""",
            """{"type":"cursor_shape","shape":"ew-resize"}""",
        )
        val iters = 50_000

        repeat(2_000) { i ->
            tryParseHotControlMessage(payloads[i and 3])
        }

        var sink = 0
        val ns = measureNanoTime {
            repeat(iters) { i ->
                val msg = tryParseHotControlMessage(payloads[i and 3]) as? DesktopControlMessage.CursorShape
                sink += msg?.shape?.length ?: 0
            }
        }
        println("PERF20261229C cursor_shape_hot_parse: ${ns / 1_000_000.0} ms (${ns / iters} ns/op) sink=$sink")
        assertTrue(sink > 0)
    }

    @Test
    fun filterPendingWakeupsPreservesEmptyAndPendingReference() {
        assertSame(emptyList<DeferredWakeup>(), filterPendingWakeups(emptyList()))
        val allPending = listOf(
            DeferredWakeup(id = "w1", status = "pending"),
            DeferredWakeup(id = "w2", status = ""),
        )
        assertSame(allPending, filterPendingWakeups(allPending))

        val mixed = listOf(
            DeferredWakeup(id = "w1", status = "pending"),
            DeferredWakeup(id = "w2", status = "done"),
        )
        val filtered = filterPendingWakeups(mixed)
        assertEquals(1, filtered.size)
        assertEquals("w1", filtered[0].id)
    }

    @Test
    fun pendingMoveActionCorrectness() {
        assertEquals(
            DesktopControlClient.PendingMoveAction.FLUSH_BEFORE,
            DesktopControlClient.pendingMoveActionForDiscrete(DesktopControlInputEvent(kind = "up", nx = 0.2, ny = 0.3)),
        )
        assertEquals(
            DesktopControlClient.PendingMoveAction.FLUSH_BEFORE,
            DesktopControlClient.pendingMoveActionForDiscrete(DesktopControlInputEvent(kind = "MOUSE_UP", nx = 0.2, ny = 0.3)),
        )
        assertEquals(
            DesktopControlClient.PendingMoveAction.FLUSH_BEFORE,
            DesktopControlClient.pendingMoveActionForDiscrete(DesktopControlInputEvent(kind = " mouseup ", nx = 0.2, ny = 0.3)),
        )
        assertEquals(
            DesktopControlClient.PendingMoveAction.FLUSH_BEFORE,
            DesktopControlClient.pendingMoveActionForDiscrete(DesktopControlInputEvent(kind = "key_down", key = "Enter")),
        )
        assertEquals(
            DesktopControlClient.PendingMoveAction.DROP,
            DesktopControlClient.pendingMoveActionForDiscrete(DesktopControlInputEvent(kind = "down", nx = 0.2, ny = 0.3)),
        )
        assertNotNull(tryParseHotControlMessage("""{"type":"cursor_shape","shape":"pointer"}"""))
    }

    @Test
    fun insertBySeqOrderedSkipsCopyOnIdenticalDuplicate() {
        val existing = sampleTaskEvents(16)
        val same = existing[8]
        assertSame(existing, insertBySeqOrdered(existing, same, replaceOnDuplicate = true) { it.seq })

        val updated = same.copy(eventType = "tool_result")
        val next = insertBySeqOrdered(existing, updated, replaceOnDuplicate = true) { it.seq }
        assertTrue(next !== existing)
        assertEquals("tool_result", next[8].eventType)
    }

    @Test
    fun normalizeAsciiLowerTrimmedReusesNormalizedInput() {
        val alreadyClean = "pointer"
        assertSame(alreadyClean, normalizeAsciiLowerTrimmed(alreadyClean, fallback = "default"))
        assertEquals("ew-resize", normalizeAsciiLowerTrimmed("  EW-Resize ", fallback = "default"))
        assertEquals("default", normalizeAsciiLowerTrimmed("", fallback = "default"))
        assertEquals("default", normalizeAsciiLowerTrimmed("   ", fallback = "default"))
    }
}
