package ai.pebble.android.data

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class TunnelAuthErrorAndDiagLogTest {
    @Test
    fun tunnelErrorMarksRaceProbe401And403AsUnauthorized() {
        val e401 = PebbleTunnel.tunnelError(
            "host health probe failed: race health probe unauthorized status 401 from peer:12D3KooW@192.168.1.10:4433",
        )
        assertTrue(e401.unauthorized)
        assertEquals(401, e401.status)
        assertTrue(e401.message.contains("peer:12D3KooW"))

        val e403 = PebbleTunnel.tunnelError(
            "host health probe failed: race health probe unauthorized status 403 from pebble-mac.ts.net:3789",
        )
        assertTrue(e403.unauthorized)
        assertEquals(403, e403.status)
        assertTrue(e403.message.contains("pebble-mac.ts.net:3789"))

        val eTimeout = PebbleTunnel.tunnelError("host health probe timed out after 1.5s")
        assertFalse(eTimeout.unauthorized)
        assertEquals(0, eTimeout.status)
    }

    @Test
    fun clientDiagnosticsLoggerBuffersConnectionErrorsWhileOffline() {
        ClientDiagnosticsLogger.clearLocal()
        ClientDiagnosticsLogger.log(
            level = "error",
            category = "conn",
            message = "connect failed: host health probe failed: race health probe unauthorized status 401 from peer:12D3KooW",
            fields = mapOf("unauthorized" to "true", "state" to "unauthorized"),
        )
        val entries = ClientDiagnosticsLogger.localEntries(category = "conn", level = "error", limit = 10)
        assertTrue("Expected offline 401 error to be present in localEntries()", entries.isNotEmpty())
        assertTrue(entries.last().message.contains("status 401"))
        assertEquals("true", entries.last().fields?.get("unauthorized"))
    }

    @Test
    fun retryableTransientTunnelErrorClassifiesTimeoutsWithoutRetryingAuth() {
        assertTrue(isRetryableTransientTunnelError(HubException("tailcat dial udp 4433: context deadline exceeded")))
        assertTrue(isRetryableTransientTunnelError(HubException("host health probe timed out after 1.5s")))
        assertFalse(isRetryableTransientTunnelError(HubException("race health probe unauthorized status 401", unauthorized = true, status = 401)))
        assertFalse(isRetryableTransientTunnelError(kotlinx.coroutines.CancellationException("cancelled")))
    }
}
