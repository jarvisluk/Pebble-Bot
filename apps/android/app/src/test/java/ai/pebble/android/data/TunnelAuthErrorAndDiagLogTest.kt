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

    @Test
    fun mobileResumeTimeoutConstantsMatchParityTargets() {
        assertEquals(1500, MOBILE_DIRECT_TIMEOUT_MS)
        assertEquals(180L, MOBILE_LAN_STAGGER_MS)
        assertEquals(2500L, MOBILE_LAN_PROBE_TIMEOUT_MS)
        assertEquals(24L * 3600L * 1000L, MESH_HINT_TTL_MS)
    }

    @Test
    fun meshEntryHintsEnforce24HourTtlAndSupportLegacyArrays() {
        val nowMs = 1_700_000_000_000L
        val freshTs = nowMs - 3_600_000L
        val expiredTs = nowMs - MESH_HINT_TTL_MS - 1_000L
        val encoded = encodeTimedMeshEntryHintsMap(
            mapOf(
                "fresh" to TimedMeshEntryHints(links = listOf("pebble://mesh/peerA@192.168.1.10:4433"), savedAtMs = freshTs),
                "expired" to TimedMeshEntryHints(links = listOf("pebble://mesh/peerB@192.168.1.11:4433"), savedAtMs = expiredTs),
            ),
        )
        val decoded = decodeTimedMeshEntryHintsMap(encoded, nowMs = nowMs)
        assertTrue(decoded.containsKey("fresh"))
        assertEquals(listOf("pebble://mesh/peerA@192.168.1.10:4433"), decoded["fresh"]?.links)
        assertFalse(decoded.containsKey("expired"))

        val legacyJson = """{"legacy":["pebble://mesh/peerC@10.0.0.2:4433"]}"""
        val decodedLegacy = decodeTimedMeshEntryHintsMap(legacyJson, nowMs = nowMs)
        assertEquals(listOf("pebble://mesh/peerC@10.0.0.2:4433"), decodedLegacy["legacy"]?.links)
        assertEquals(nowMs, decodedLegacy["legacy"]?.savedAtMs)
    }

    @Test
    fun directMeshHintsEnforce24HourTtlAndSupportLegacyStrings() {
        val nowMs = 1_700_000_000_000L
        val freshTs = nowMs - 1_000L
        val expiredTs = nowMs - MESH_HINT_TTL_MS - 5_000L
        val encoded = encodeTimedDirectMeshHintsMap(
            mapOf(
                "fresh" to TimedDirectMeshHint(link = "pebble://mesh/peerA@192.168.1.10:4433", savedAtMs = freshTs),
                "expired" to TimedDirectMeshHint(link = "pebble://mesh/peerB@192.168.1.11:4433", savedAtMs = expiredTs),
            ),
        )
        val decoded = decodeTimedDirectMeshHintsMap(encoded, nowMs = nowMs)
        assertEquals("pebble://mesh/peerA@192.168.1.10:4433", decoded["fresh"]?.link)
        assertFalse(decoded.containsKey("expired"))

        val legacyJson = """{"legacy":"pebble://mesh/peerC@10.0.0.2:4433"}"""
        val decodedLegacy = decodeTimedDirectMeshHintsMap(legacyJson, nowMs = nowMs)
        assertEquals("pebble://mesh/peerC@10.0.0.2:4433", decodedLegacy["legacy"]?.link)
        assertEquals(nowMs, decodedLegacy["legacy"]?.savedAtMs)
    }

    @Test
    fun retryableUploadErrorClassifiesVpnInterruptsWithoutRetryingClientErrors() {
        assertTrue(isRetryableUploadError(java.io.IOException("connection reset by peer")))
        assertTrue(isRetryableUploadError(java.net.SocketTimeoutException("read timed out")))
        assertTrue(isRetryableUploadError(HubException("interrupted", status = 408, code = "upload_interrupted")))
        assertTrue(isRetryableUploadError(HubException("timeout", status = 504, code = "tunnel_timeout")))
        assertTrue(isRetryableUploadError(HubException("bad gateway", status = 502, code = "tunnel_bad_gateway")))
        assertFalse(isRetryableUploadError(HubException("too large", status = 413, code = "attachment_too_large")))
        assertFalse(isRetryableUploadError(HubException("bad request", status = 400, code = "upload_invalid")))
        assertFalse(isRetryableUploadError(HubException("unauthorized", unauthorized = true, status = 401)))
        assertFalse(isRetryableUploadError(kotlinx.coroutines.CancellationException("cancelled")))
    }

    @Test
    fun siblingPeerUnauthorizedErrorIsDistinguishedFromPrimary401() {
        val primary = "pebble://mesh/a0c19999deadbeef@192.168.1.50:4433"
        val siblingErr = PebbleTunnel.tunnelError(
            "host health probe failed: race health probe unauthorized status 401 from peer:4693abcd@10.0.0.2:4433",
        )
        assertEquals("4693abcd", extractUnauthorizedPeerShortId(siblingErr))
        assertTrue(isSiblingPeerUnauthorizedError(siblingErr, primary))

        val primaryErr = PebbleTunnel.tunnelError(
            "host health probe failed: race health probe unauthorized status 401 from peer:a0c19999@192.168.1.50:4433",
        )
        assertEquals("a0c19999", extractUnauthorizedPeerShortId(primaryErr))
        assertFalse(isSiblingPeerUnauthorizedError(primaryErr, primary))

        assertFalse(isSiblingPeerUnauthorizedError(siblingErr, "https://hub.example.com"))
        assertFalse(isSiblingPeerUnauthorizedError(HubException("tailcat dial udp 4433: context deadline exceeded"), primary))
    }

    @Test
    fun retryableTunnelErrorMatchesTunnelTimeoutAndBadGatewayOnly() {
        assertTrue(isRetryableTunnelError(HubException("timeout", status = 504, code = "tunnel_timeout")))
        assertTrue(isRetryableTunnelError(HubException("bad gateway", status = 502, code = "tunnel_bad_gateway")))
        assertTrue(isRetryableTunnelError(HubException("gateway timeout", status = 504)))
        assertTrue(isRetryableTunnelError(HubException("bad gateway", status = 502)))
        assertTrue(isRetryableTunnelError(java.io.IOException("connection reset by peer")))
        assertFalse(isRetryableTunnelError(HubException("unauthorized", unauthorized = true, status = 401)))
        assertFalse(isRetryableTunnelError(HubException("bad request", status = 400)))
        assertFalse(isRetryableTunnelError(HubException("internal error", status = 500)))
        assertFalse(isRetryableTunnelError(kotlinx.coroutines.CancellationException("cancelled")))
    }
}
