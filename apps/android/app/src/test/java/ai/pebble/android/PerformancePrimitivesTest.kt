package ai.pebble.android

import ai.pebble.android.data.HubJson
import ai.pebble.android.data.KeyedStateMap
import ai.pebble.android.data.coalesceChunkBatch
import ai.pebble.android.data.numField
import ai.pebble.android.data.strField
import ai.pebble.android.ui.chat.MarkdownParser
import androidx.compose.runtime.snapshots.Snapshot
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class PerformancePrimitivesTest {
    private fun jsonObj(raw: String): JsonObject = HubJson.parseToJsonElement(raw).jsonObject

    @Test
    fun keyedStateMapIsolatesPerKeySnapshotReads() {
        val map = KeyedStateMap<String>()
        map["botA"] = "v1"
        map["botB"] = "b1"

        val observedByA = HashSet<Any>()
        val snapA = Snapshot.takeSnapshot(readObserver = { observedByA.add(it) })
        try {
            snapA.enter {
                assertEquals("v1", map["botA"])
            }
        } finally {
            snapA.dispose()
        }

        val writtenByB = HashSet<Any>()
        val snapB = Snapshot.takeMutableSnapshot(writeObserver = { writtenByB.add(it) })
        try {
            snapB.enter {
                map["botB"] = "b2"
                map["botC"] = "c1"
            }
            snapB.apply().check()
        } finally {
            snapB.dispose()
        }

        assertTrue(observedByA.isNotEmpty())
        assertTrue(writtenByB.isNotEmpty())
        assertTrue(observedByA.intersect(writtenByB).isEmpty())

        val writtenByA = HashSet<Any>()
        val snapWriteA = Snapshot.takeMutableSnapshot(writeObserver = { writtenByA.add(it) })
        try {
            snapWriteA.enter {
                map["botA"] = "v2"
            }
            snapWriteA.apply().check()
        } finally {
            snapWriteA.dispose()
        }
        assertTrue(observedByA.intersect(writtenByA).isNotEmpty())

        assertEquals(setOf("botA", "botB", "botC"), map.keys)

        // Verify size/isEmpty do not subscribe to per-key value updates.
        val observedBySize = HashSet<Any>()
        val snapSize = Snapshot.takeSnapshot(readObserver = { observedBySize.add(it) })
        try {
            snapSize.enter {
                assertEquals(3, map.size)
                assertFalse(map.isEmpty())
            }
        } finally {
            snapSize.dispose()
        }
        val writtenValueOnly = HashSet<Any>()
        val snapValueOnly = Snapshot.takeMutableSnapshot(writeObserver = { writtenValueOnly.add(it) })
        try {
            snapValueOnly.enter {
                map["botB"] = "b3"
            }
            snapValueOnly.apply().check()
        } finally {
            snapValueOnly.dispose()
        }
        assertTrue(observedBySize.intersect(writtenValueOnly).isEmpty())

        assertEquals("v2", map.remove("botA"))
        assertNull(map["botA"])
        assertFalse(map.containsKey("botA"))
        assertEquals(2, map.size)
        map.clear()
        assertEquals(0, map.size)
        assertTrue(map.isEmpty())
    }

    @Test
    fun coalesceChunkBatchMergesSameTargetAndPreservesSegmentTransitions() {
        val batch = listOf(
            "turn_chunk" to jsonObj("""{"botId":"b1","turnId":"t1","segmentSeq":1,"interimKind":"prose","chunk":"Hello "}"""),
            "task_chunk" to jsonObj("""{"taskId":"tk1","chunk":"step 1 "}"""),
            "turn_chunk" to jsonObj("""{"botId":"b1","turnId":"t1","segmentSeq":1,"interimKind":"prose","chunk":"world"}"""),
            "task_chunk" to jsonObj("""{"taskId":"tk1","chunk":"done"}"""),
            "turn_chunk" to jsonObj("""{"botId":"b1","turnId":"t1","segmentSeq":2,"interimKind":"thought","interimText":"Thinking..."}"""),
            "turn_chunk" to jsonObj("""{"botId":"b2","turnId":"t9","segmentSeq":1,"chunk":"other"}"""),
        )

        val coalesced = coalesceChunkBatch(batch)
        assertEquals(4, coalesced.size)

        assertEquals("turn_chunk", coalesced[0].first)
        assertEquals("b1", coalesced[0].second.strField("botId"))
        assertEquals(1L, coalesced[0].second.numField("segmentSeq"))
        assertEquals("Hello world", coalesced[0].second.strField("chunk"))

        assertEquals("task_chunk", coalesced[1].first)
        assertEquals("tk1", coalesced[1].second.strField("taskId"))
        assertEquals("step 1 done", coalesced[1].second.strField("chunk"))

        assertEquals("turn_chunk", coalesced[2].first)
        assertEquals(2L, coalesced[2].second.numField("segmentSeq"))
        assertEquals("Thinking...", coalesced[2].second.strField("interimText"))

        assertEquals("turn_chunk", coalesced[3].first)
        assertEquals("b2", coalesced[3].second.strField("botId"))
        assertEquals("other", coalesced[3].second.strField("chunk"))
    }

    @Test
    fun markdownParserUncachedMatchesCachedOutput() {
        val src = "# Title\n\n- item 1\n- item 2\n\n```kotlin\nval x = 1\n```"
        val cached = MarkdownParser.parse(src, useCache = true)
        val uncached = MarkdownParser.parse(src, useCache = false)
        assertEquals(cached, uncached)
    }
}
