package ai.pebble.android.data

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class NetworkSwitchTrackerTest {
    @Test
    fun suppressesInitialAndDuplicateTransports() {
        val tracker = PebbleStore.NetworkSwitchTracker()
        assertFalse(tracker.observe("wifi"))
        assertFalse(tracker.observe("wifi"))

        val seeded = PebbleStore.NetworkSwitchTracker()
        seeded.seed("wifi")
        assertFalse(seeded.observe("wifi"))
    }

    @Test
    fun detectsInterfaceSwitchesAndLostRecovery() {
        val tracker = PebbleStore.NetworkSwitchTracker()
        tracker.seed("wifi")
        assertTrue(tracker.observe("cellular"))
        assertFalse(tracker.observe("cellular"))
        assertTrue(tracker.observe("wifi"))
        tracker.onLost()
        assertTrue(tracker.observe("wifi"))
        assertTrue(tracker.observe("ethernet"))
        assertFalse(tracker.observe("none"))
        assertTrue(tracker.observe("cellular"))
    }
}
