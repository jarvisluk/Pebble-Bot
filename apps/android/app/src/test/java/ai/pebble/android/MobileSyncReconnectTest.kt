package ai.pebble.android

import ai.pebble.android.data.ConnectionBannerPolicy
import ai.pebble.android.data.ForegroundFailoverPolicy
import ai.pebble.android.data.MessageLoadRetryPolicy
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class MobileSyncReconnectTest {
    @Test
    fun silentReconnectGraceExtendsForMeshAndTailcat() {
        assertEquals(800L, ConnectionBannerPolicy.EMPTY_CONTENT_DELAY_MS)
        assertEquals(2_500L, ConnectionBannerPolicy.CACHED_CONTENT_DELAY_MS)
        assertEquals(2_500L, ConnectionBannerPolicy.silentReconnectGraceMs(isMeshOrTailcat = false))
        assertEquals(5_500L, ConnectionBannerPolicy.silentReconnectGraceMs(isMeshOrTailcat = true))
    }

    @Test
    fun messageLoadRetryPolicyMatchesIosBackoff() {
        assertEquals(250L, MessageLoadRetryPolicy.delayMs(0))
        assertEquals(750L, MessageLoadRetryPolicy.delayMs(1))
        assertEquals(2_000L, MessageLoadRetryPolicy.delayMs(2))
        assertNull(MessageLoadRetryPolicy.delayMs(3))
        assertNull(MessageLoadRetryPolicy.delayMs(-1))
    }

    @Test
    fun foregroundFailoverPolicyEnforcesThresholdForegroundAndCooldown() {
        val t0 = 1_765_000_000_000L
        assertFalse(
            ForegroundFailoverPolicy.shouldTriggerFailover(
                consecutiveFailures = 1,
                inForeground = true,
                hasActiveServer = true,
                lastFailoverAtMs = 0L,
                nowMs = t0,
            ),
        )
        assertTrue(
            ForegroundFailoverPolicy.shouldTriggerFailover(
                consecutiveFailures = 1,
                idleTimedOut = true,
                inForeground = true,
                hasActiveServer = true,
                lastFailoverAtMs = 0L,
                nowMs = t0,
            ),
        )
        assertTrue(ForegroundFailoverPolicy.SSE_IDLE_TIMEOUT_MS <= 12_000L)
        assertTrue(
            ForegroundFailoverPolicy.shouldTriggerFailover(
                consecutiveFailures = 2,
                inForeground = true,
                hasActiveServer = true,
                lastFailoverAtMs = 0L,
                nowMs = t0,
            ),
        )
        assertFalse(
            ForegroundFailoverPolicy.shouldTriggerFailover(
                consecutiveFailures = 3,
                inForeground = false,
                hasActiveServer = true,
                lastFailoverAtMs = 0L,
                nowMs = t0,
            ),
        )
        assertFalse(
            ForegroundFailoverPolicy.shouldTriggerFailover(
                consecutiveFailures = 3,
                inForeground = true,
                hasActiveServer = false,
                lastFailoverAtMs = 0L,
                nowMs = t0,
            ),
        )
        assertFalse(
            ForegroundFailoverPolicy.shouldTriggerFailover(
                consecutiveFailures = 3,
                inForeground = true,
                hasActiveServer = true,
                lastFailoverAtMs = t0,
                nowMs = t0 + 3_000L,
            ),
        )
        assertTrue(
            ForegroundFailoverPolicy.shouldTriggerFailover(
                consecutiveFailures = 3,
                inForeground = true,
                hasActiveServer = true,
                lastFailoverAtMs = t0,
                nowMs = t0 + 10_000L,
            ),
        )
    }
}
