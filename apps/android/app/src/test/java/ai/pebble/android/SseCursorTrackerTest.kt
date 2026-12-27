package ai.pebble.android
import ai.pebble.android.data.SseCursorTracker; import org.junit.Assert.assertEquals; import org.junit.Assert.assertFalse; import org.junit.Assert.assertNull; import org.junit.Assert.assertTrue; import org.junit.Test
class SseCursorTrackerTest {
    @Test fun parsesNumericAndEpochCursors() { assertEquals("" to 42L, SseCursorTracker.parseCursor("42")); assertEquals("ep1" to 42L, SseCursorTracker.parseCursor("ep1:42")); assertEquals("ep1" to 0L, SseCursorTracker.parseCursor("ep1:0")); assertNull(SseCursorTracker.parseCursor("")); assertNull(SseCursorTracker.parseCursor(":42")); assertNull(SseCursorTracker.parseCursor("ep1:")); assertNull(SseCursorTracker.parseCursor("ep1:-1")); assertNull(SseCursorTracker.parseCursor("bad:ep:42")) }
    @Test fun detectsSequenceGapRegressionEpochChangeAndResyncBaseline() {
        val tracker = SseCursorTracker(); assertFalse(tracker.observe(event = "bot_status", eventId = "ep1:50", payloadSeq = 50L)); assertEquals("ep1:50", tracker.lastEventId); assertEquals("ep1", tracker.lastEpoch); assertEquals(50L, tracker.lastSeq); assertFalse(tracker.observe(event = "turn_chunk", eventId = "ep1:51", payloadSeq = 51L)); assertFalse(tracker.observe(event = "message", eventId = "ep1:52", payloadSeq = 52L)); assertTrue(tracker.observe(event = "bot_status", eventId = "ep1:55", payloadSeq = 55L)); assertEquals("ep1:55", tracker.lastEventId); assertEquals(55L, tracker.lastSeq); assertTrue(tracker.observe(event = "bot_status", eventId = "ep1:3", payloadSeq = 3L)); assertEquals(3L, tracker.lastSeq); assertTrue(tracker.observe(event = "bot_status", eventId = "ep2:4", payloadSeq = 4L)); assertEquals("ep2", tracker.lastEpoch); assertFalse(tracker.observe(event = "resync_required", eventId = "ep3:120", payloadSeq = null, payloadEpoch = "ep3", payloadLatestSeq = 120L)); assertEquals("ep3:120", tracker.lastEventId); assertEquals("ep3", tracker.lastEpoch); assertEquals(120L, tracker.lastSeq); assertFalse(tracker.observe(event = "bot_status", eventId = "ep3:121", payloadSeq = 121L))
    }
    @Test fun resyncRequiredFallbackUpdatesZeroBaselineCleanly() { val tracker = SseCursorTracker(); assertFalse(tracker.observe(event = "resync_required", eventId = "", payloadSeq = null, payloadEpoch = "ep4", payloadLatestSeq = 0L)); assertEquals("ep4:0", tracker.lastEventId); assertEquals("ep4", tracker.lastEpoch); assertEquals(0L, tracker.lastSeq); assertFalse(tracker.observe(event = "message", eventId = "ep4:1", payloadSeq = 1L)) }
    @Test fun seedsCursorFromBootstrapWithoutTriggeringGap() {
        val tracker = SseCursorTracker()
        tracker.seedFromBootstrap(eventCursor = "ep9:42", eventSeq = 42L)
        assertEquals("ep9:42", tracker.lastEventId)
        assertEquals("ep9", tracker.lastEpoch)
        assertEquals(42L, tracker.lastSeq)
        assertFalse(tracker.observe(event = "message", eventId = "ep9:43", payloadSeq = 43L))
    }
    @Test fun seedsEpochZeroCursorFromBootstrapOnColdStart() {
        val tracker = SseCursorTracker()
        tracker.seedFromBootstrap(eventCursor = "ep0:0", eventSeq = 0L)
        assertEquals("ep0:0", tracker.lastEventId)
        assertEquals("ep0", tracker.lastEpoch)
        assertEquals(0L, tracker.lastSeq)
        assertFalse(tracker.observe(event = "message", eventId = "ep0:1", payloadSeq = 1L))
        tracker.seedFromBootstrap(eventCursor = "ep0:0", eventSeq = 0L)
        assertEquals("ep0:1", tracker.lastEventId)
        tracker.seedFromBootstrap(eventCursor = "epNew:0", eventSeq = 0L)
        assertEquals("epNew:0", tracker.lastEventId)
        assertEquals("epNew", tracker.lastEpoch)
        assertEquals(0L, tracker.lastSeq)
    }
}
