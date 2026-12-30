package ai.pebble.android.data

import android.content.SharedPreferences
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

private class InMemorySharedPreferences : SharedPreferences {
    private val data = LinkedHashMap<String, Any?>()

    override fun getAll(): MutableMap<String, *> = LinkedHashMap(data)
    override fun getString(key: String?, defValue: String?): String? = (data[key] as? String) ?: defValue
    override fun getStringSet(key: String?, defValues: MutableSet<String>?): MutableSet<String>? = defValues
    override fun getInt(key: String?, defValue: Int): Int = (data[key] as? Int) ?: defValue
    override fun getLong(key: String?, defValue: Long): Long = (data[key] as? Long) ?: defValue
    override fun getFloat(key: String?, defValue: Float): Float = (data[key] as? Float) ?: defValue
    override fun getBoolean(key: String?, defValue: Boolean): Boolean = (data[key] as? Boolean) ?: defValue
    override fun contains(key: String?): Boolean = data.containsKey(key)
    override fun edit(): SharedPreferences.Editor = object : SharedPreferences.Editor {
        private val pending = LinkedHashMap<String, Any?>()
        private val removals = HashSet<String>()
        private var clearAll = false
        override fun putString(key: String?, value: String?) = apply { if (key != null) pending[key] = value }
        override fun putStringSet(key: String?, values: MutableSet<String>?) = apply {}
        override fun putInt(key: String?, value: Int) = apply { if (key != null) pending[key] = value }
        override fun putLong(key: String?, value: Long) = apply { if (key != null) pending[key] = value }
        override fun putFloat(key: String?, value: Float) = apply { if (key != null) pending[key] = value }
        override fun putBoolean(key: String?, value: Boolean) = apply { if (key != null) pending[key] = value }
        override fun remove(key: String?) = apply { if (key != null) removals.add(key) }
        override fun clear() = apply { clearAll = true }
        override fun commit(): Boolean { apply(); return true }
        override fun apply() {
            if (clearAll) data.clear()
            for (k in removals) data.remove(k)
            for ((k, v) in pending) {
                if (v == null) data.remove(k) else data[k] = v
            }
        }
    }
    override fun registerOnSharedPreferenceChangeListener(listener: SharedPreferences.OnSharedPreferenceChangeListener?) {}
    override fun unregisterOnSharedPreferenceChangeListener(listener: SharedPreferences.OnSharedPreferenceChangeListener?) {}
}

class StructuredAuthAndRouteHintsTest {
    @Test
    fun structuredHubExceptionDistinguishesAuthRevokedAndPeerMismatch() {
        val revoked = HubException("revoked", unauthorized = true, status = 401, code = HubException.CODE_AUTH_REVOKED, peerId = "peerA", retryable = false)
        assertTrue(revoked.isAuthRevoked)
        assertFalse(revoked.isPeerTokenMismatch)
        assertFalse(isRetryableTunnelError(revoked))

        val mismatch = HubException("mismatch", unauthorized = true, status = 401, code = HubException.CODE_PEER_TOKEN_MISMATCH, peerId = "peerB", retryable = true)
        assertFalse(mismatch.isAuthRevoked)
        assertTrue(mismatch.isPeerTokenMismatch)
        assertTrue(isRetryableTunnelError(mismatch))
        assertTrue(isSiblingPeerUnauthorizedError(mismatch, "pebble://mesh/peerA@10.0.0.1:4433"))

        val legacy401 = HubException("unauthorized", unauthorized = true, status = 401)
        assertTrue(legacy401.isAuthRevoked)
        assertFalse(legacy401.isPeerTokenMismatch)
    }

    @Test
    fun tunnelErrorParsesStructuredTunnelStartResp() {
        val mismatch = PebbleTunnel.tunnelError(
            TunnelStartResp(
                error = "race health probe unauthorized status 401 from peer:4693abcd",
                errorCode = "peer_token_mismatch",
                peerId = "4693abcd",
                retryable = true,
                httpStatus = 401,
            ),
        )
        assertTrue(mismatch.isPeerTokenMismatch)
        assertFalse(mismatch.isAuthRevoked)
        assertEquals("4693abcd", mismatch.peerId)
        assertEquals(401, mismatch.status)

        val revoked = PebbleTunnel.tunnelError(
            TunnelStartResp(
                error = "race health probe unauthorized status 401 from peer:a0c19999",
                errorCode = "auth_revoked",
                peerId = "a0c19999",
                retryable = false,
                httpStatus = 401,
            ),
        )
        assertTrue(revoked.isAuthRevoked)
        assertFalse(revoked.isPeerTokenMismatch)
        assertFalse(isSiblingPeerUnauthorizedError(revoked, "pebble://mesh/a0c19999@192.168.1.50:4433"))
    }

    @Test
    fun idempotentHttpRequestAllowlist() {
        assertTrue(isIdempotentHttpRequest("GET"))
        assertTrue(isIdempotentHttpRequest("HEAD"))
        assertTrue(isIdempotentHttpRequest("PUT"))
        assertTrue(isIdempotentHttpRequest("DELETE"))
        assertFalse(isIdempotentHttpRequest("POST"))
        assertFalse(isIdempotentHttpRequest("POST", body = mapOf("message" to "hi")))
        assertTrue(isIdempotentHttpRequest("POST", headers = mapOf("Idempotency-Key" to "k-1")))
        assertTrue(isIdempotentHttpRequest("POST", body = mapOf("clientMsgId" to "cmsg_123")))
    }

    @Test
    fun profileRouteHintsV2LazyMigrationDemoteAndLru() {
        val prefs = InMemorySharedPreferences()
        val now = 1_700_000_000_000L
        val legacyKey = "profile:p1|pebble://mesh/peera"
        prefs.edit()
            .putString(ProfileRouteHintsStore.LEGACY_WINNERS_KEY_V1, """{"$legacyKey":"http://192.168.1.10:3789|$now"}""")
            .putString(ProfileRouteHintsStore.LEGACY_MESH_ENTRY_HINTS_KEY_V1, """{"$legacyKey":{"links":["pebble://mesh/peera@192.168.1.10:4433","pebble://mesh/peerb@192.168.1.11:4433"],"savedAt":$now}}""")
            .apply()

        val store = ProfileRouteHintsStore(prefs, maxProfiles = 2)
        val migrated = store.load("p1", legacyHintKey = legacyKey, nowMs = now)
        assertNotNull(migrated)
        assertEquals("http://192.168.1.10:3789", migrated?.winner?.endpoint)
        assertEquals(2, migrated?.meshEntryLinks?.size)

        // Demote peerA -> peerB moves ahead, cooldown tracked
        store.demotePeer("p1", "peera", cooldownMs = 120_000L, nowMs = now + 1_000L)
        val ordered = store.orderedMeshLinks("p1", nowMs = now + 2_000L)
        assertEquals("pebble://mesh/peerb@192.168.1.11:4433", ordered.first())

        // Invalidate winner clears winner without wiping meshEntryLinks
        store.invalidateWinner("p1", nowMs = now + 3_000L)
        val afterInv = store.load("p1", nowMs = now + 3_000L)
        assertNull(afterInv?.winner)
        assertEquals(2, afterInv?.meshEntryLinks?.size)

        // LRU cap evicts oldest profile
        store.recordWinner("p2", "http://192.168.1.20:3789", isStandby = false, isTunnel = false, nowMs = now + 4_000L)
        store.recordWinner("p3", "http://192.168.1.30:3789", isStandby = false, isTunnel = false, nowMs = now + 5_000L)
        assertNull(store.load("p1", nowMs = now + 6_000L))
        assertNotNull(store.load("p2", nowMs = now + 6_000L))
        assertNotNull(store.load("p3", nowMs = now + 6_000L))

        // TTL expiry (>24h)
        assertNull(store.load("p2", nowMs = now + ProfileRouteHintsStore.DEFAULT_TTL_MS + 10_000L))
    }

    @Test
    fun saveDirectMeshHintPreservesExistingMeshLinksAndPromoteClearsDemotionWithin30s() {
        val prefs = InMemorySharedPreferences()
        val now = 1_700_000_000_000L
        val store = ProfileRouteHintsStore(prefs, maxProfiles = 4)
        val linkA = "pebble://mesh/peera@192.168.1.10:4433"
        val linkB = "pebble://mesh/peerb@192.168.1.11:4433"
        val linkDirect = "pebble://mesh/peerc@192.168.1.12:4433"

        store.saveMeshHints("p1", links = listOf(linkA, linkB), directMeshLink = null, nowMs = now)
        store.demotePeer("p1", "peera", cooldownMs = 120_000L, nowMs = now + 1_000L)
        assertEquals(linkB, store.orderedMeshLinks("p1", nowMs = now + 2_000L).first())

        // Promote linkA within 30s even though it is already first in stored meshEntryLinks.
        store.promoteMeshLink("p1", linkA, nowMs = now + 3_000L)
        val reloaded = ProfileRouteHintsStore(prefs, maxProfiles = 4)
        assertTrue(reloaded.load("p1", nowMs = now + 4_000L)?.demotedPeers.orEmpty().isEmpty())
        assertEquals(linkA, reloaded.orderedMeshLinks("p1", nowMs = now + 4_000L).first())

        // saveMeshHints(links = null, directMeshLink = d) preserves existing multi-host meshEntryLinks.
        reloaded.saveMeshHints("p1", links = null, directMeshLink = linkDirect, nowMs = now + 5_000L)
        val afterDirect = reloaded.load("p1", nowMs = now + 6_000L)
        assertEquals(linkDirect, afterDirect?.directMeshLink)
        assertEquals(listOf(linkA, linkB), afterDirect?.meshEntryLinks)

        // When no meshEntryLinks exist yet, directMeshLink still seeds meshEntryLinks.
        reloaded.saveMeshHints("p2", links = null, directMeshLink = linkDirect, nowMs = now + 7_000L)
        assertEquals(listOf(linkDirect), reloaded.load("p2", nowMs = now + 8_000L)?.meshEntryLinks)
    }

    @Test
    fun warmRouteAmbiguousIsNotTransientAndCrossHostDupMessagesCollapse() {
        val ambig = HubException(message = "uncertain", status = 504, code = HubException.CODE_WARM_ROUTE_AMBIGUOUS, retryable = false)
        assertTrue(ambig.isWarmRouteAmbiguous)
        assertFalse(ambig.isTunnelTransient)
        assertFalse(isRetryableTunnelError(ambig))
        assertFalse(isDefinitelyPreExecutionError(ambig))

        val mismatch = HubException(message = "mismatch", status = 401, code = HubException.CODE_PEER_TOKEN_MISMATCH)
        assertTrue(isDefinitelyPreExecutionError(mismatch))
        assertTrue(isDefinitelyPreExecutionError(java.net.ConnectException("refused")))
        assertFalse(isDefinitelyPreExecutionError(java.net.SocketTimeoutException("timeout")))

        val mA = ChatMessage(
            id = "msg_predator_1",
            botId = "slate",
            role = "user",
            text = "do",
            clientMsgId = "cmsg_dup_android",
            originHost = "predator-a0c1",
            createdAt = "2026-12-28T05:11:45.599Z",
        )
        val mB = ChatMessage(
            id = "msg_macmini_2",
            botId = "slate",
            role = "user",
            text = "do",
            clientMsgId = "cmsg_dup_android",
            originHost = "junrongs-mac-mini-local-5c08",
            botReadAt = "2026-12-28T05:11:51.000Z",
            createdAt = "2026-12-28T05:11:50.507Z",
        )
        val merged = mergeFetchedMessages(fetched = listOf(mA, mB), current = emptyList(), preFetchIds = emptySet())
        assertEquals(1, merged.messages.size)
        assertEquals("msg_predator_1", merged.messages[0].id)
        assertEquals("2026-12-28T05:11:51.000Z", merged.messages[0].botReadAt)
    }

    @Test
    fun errTextLocalizesTunnelCodesAndRawRaceChainsWithoutLeakingGoErrors() {
        val rawRace = "mdns: mdns no matching lan peer; lan: context deadline exceeded; wan: context deadline exceeded (x2)"
        val transient = PebbleTunnel.tunnelError(
            TunnelStartResp(
                error = rawRace,
                errorCode = HubException.CODE_TUNNEL_TRANSIENT,
                detail = rawRace,
                retryable = true,
            ),
        )
        assertTrue(transient.isTunnelTransient)
        assertTrue(isRetryableTunnelError(transient))
        assertEquals(rawRace, transient.detail)
        val transientUi = errText(transient, "fallback")
        assertEquals(ai.pebble.android.i18n.L.t("netTunnelUnavailable"), transientUi)
        assertFalse(transientUi.contains("context deadline exceeded"))
        assertFalse(transientUi.contains("mdns:"))

        val timeout = PebbleTunnel.tunnelError(
            TunnelStartResp(
                error = "tailcat: context deadline exceeded; wan: context deadline exceeded (x2)",
                errorCode = HubException.CODE_TUNNEL_TIMEOUT,
                retryable = true,
            ),
        )
        assertEquals(ai.pebble.android.i18n.L.t("netTimeout"), errText(timeout, "fallback"))

        val relayFailed = PebbleTunnel.tunnelError(
            TunnelStartResp(
                error = "relay: handshake rejected; wan: connection refused",
                errorCode = HubException.CODE_TUNNEL_RELAY_FAILED,
                retryable = true,
            ),
        )
        assertTrue(relayFailed.isTunnelTransient)
        assertTrue(isRetryableTunnelError(relayFailed))
        assertEquals(ai.pebble.android.i18n.L.t("netRelayFailed"), errText(relayFailed, "fallback"))

        val unreach = PebbleTunnel.tunnelError(
            TunnelStartResp(
                error = "no dialable tunnel candidates",
                errorCode = HubException.CODE_TUNNEL_UNREACHABLE,
                retryable = true,
            ),
        )
        assertTrue(unreach.isTunnelTransient)
        assertEquals(ai.pebble.android.i18n.L.t("netTunnelUnavailable"), errText(unreach, "fallback"))

        // Legacy FFI error without errorCode must still be sanitized instead of leaking raw Go chain.
        val legacyRaw = HubException(rawRace)
        assertEquals(ai.pebble.android.i18n.L.t("netTunnelUnavailable"), errText(legacyRaw, "fallback"))

        // Ordinary domain errors stay intact.
        assertEquals("Bot already exists", errText(HubException("Bot already exists", status = 409), "fallback"))
    }
}
