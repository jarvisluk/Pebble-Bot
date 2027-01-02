package ai.pebble.android

import ai.pebble.android.data.DeferredWakeup
import ai.pebble.android.ui.chat.hasPendingTimedWakeup
import ai.pebble.android.ui.settings.shouldStopMeshInviteCountdown
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.Instant

class CountdownExpiryTest {
    @Test
    fun meshInviteCountdownStopsOnlyWhenExpiresAtReached() {
        val expMs = 1_700_000_000_000L
        assertFalse(shouldStopMeshInviteCountdown(expMs = null, nowMs = expMs))
        assertFalse(shouldStopMeshInviteCountdown(expMs = expMs, nowMs = expMs - 1L))
        assertTrue(shouldStopMeshInviteCountdown(expMs = expMs, nowMs = expMs))
        assertTrue(shouldStopMeshInviteCountdown(expMs = expMs, nowMs = expMs + 5_000L))
    }

    @Test
    fun timedWakeupLoopStopsOnceAllDeadlinesExpire() {
        val nowMs = Instant.parse("2027-01-02T03:00:00Z").toEpochMilli()
        val futureFire = DeferredWakeup(id = "w1", fireAt = "2027-01-02T03:00:05Z")
        val exactFire = DeferredWakeup(id = "w2", fireAt = "2027-01-02T03:00:00Z")
        val pastFire = DeferredWakeup(id = "w3", fireAt = "2027-01-02T02:59:59Z")
        val futureTimeout = DeferredWakeup(id = "w4", timeoutAt = "2027-01-02T03:01:00Z")
        val pastTimeout = DeferredWakeup(id = "w5", timeoutAt = "2027-01-02T02:59:00Z")
        val invalidTimestamp = DeferredWakeup(id = "w6", fireAt = "not-a-timestamp")

        assertFalse(hasPendingTimedWakeup(emptyList(), nowMs))
        assertFalse(hasPendingTimedWakeup(listOf(exactFire, pastFire, pastTimeout), nowMs))
        assertFalse(hasPendingTimedWakeup(listOf(invalidTimestamp), nowMs))
        assertTrue(hasPendingTimedWakeup(listOf(pastFire, futureFire), nowMs))
        assertTrue(hasPendingTimedWakeup(listOf(pastFire, futureTimeout), nowMs))
    }
}
