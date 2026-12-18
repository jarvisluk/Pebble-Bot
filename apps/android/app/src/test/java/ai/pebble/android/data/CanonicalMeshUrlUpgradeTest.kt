package ai.pebble.android.data

import ai.pebble.android.ui.nav.DeepLinkRoute
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class CanonicalMeshUrlUpgradeTest {
    private val pid = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

    @Test
    fun normalizeAndValidateAcceptCanonicalAndLegacySchemes() {
        val canon = "pebble://mesh/$pid@192.168.1.5:43237?relay=wss://relay.test&tailcat=tc-home"
        val legacyMesh = "mesh://$pid@192.168.1.5:43237?relay=wss://relay.test&tailcat=tc-home"
        val legacyTailcat = "tailcat://connect/tc-home?port=3789"

        val nCanon = normalizeAddress("$canon#token=tok1")
        assertTrue(nCanon.isMesh)
        assertFalse(nCanon.isTailcat)
        assertEquals(canon, nCanon.cleanAddress)
        assertEquals("tok1", nCanon.token)

        val nLeg = normalizeAddress("$legacyMesh#token=tok2")
        assertTrue(nLeg.isMesh)
        assertEquals(legacyMesh, nLeg.cleanAddress)
        assertEquals("tok2", nLeg.token)

        val nTc = normalizeAddress(legacyTailcat)
        assertTrue(nTc.isTailcat)
        assertFalse(nTc.isMesh)

        assertTrue(hasDualPathMeshLink(canon))
        assertTrue(hasDualPathMeshLink(legacyMesh))
        assertFalse(isPrivateLanOnlyMeshLink(canon))
        assertTrue(isPrivateLanOnlyMeshLink("pebble://mesh/$pid@192.168.1.5:43237"))
        assertTrue(isPrivateLanOnlyMeshLink("mesh://$pid@192.168.1.5:43237"))

        assertTrue(DeepLinkRoute.isAllowedConnectLink(canon))
        assertTrue(DeepLinkRoute.isAllowedConnectLink(legacyMesh))
        assertTrue(DeepLinkRoute.isAllowedConnectLink(legacyTailcat))
    }

    @Test
    fun preferredUpgradedMeshAddressUpgradesLegacyTailcatAndMeshSafely() {
        val legacyMeshWAN = "mesh://$pid@192.168.1.5:43237?relay=wss://relay.test&tailcat=tc-home"
        val canonicalMeshWAN = "pebble://mesh/$pid@192.168.1.5:43237?relay=wss://relay.test&tailcat=tc-home"
        val legacyMeshLAN = "mesh://$pid@192.168.1.5:43237"
        val canonicalMeshLAN = "pebble://mesh/$pid@192.168.1.5:43237"
        val legacyTailcat = "tailcat://connect/tc-home?port=3789"

        // Already canonical -> no-op
        assertNull(preferredUpgradedMeshAddress(canonicalMeshWAN, listOf(canonicalMeshWAN), canonicalMeshWAN))

        // Legacy tailcat:// upgrades to WAN-capable pebble://mesh/...
        assertEquals(
            canonicalMeshWAN,
            preferredUpgradedMeshAddress(legacyTailcat, listOf(legacyMeshLAN, legacyMeshWAN), null),
        )

        // Legacy tailcat:// must NOT downgrade to LAN-only mesh link
        assertNull(
            preferredUpgradedMeshAddress(legacyTailcat, listOf(legacyMeshLAN), canonicalMeshLAN),
        )

        // Legacy bare mesh:// with WAN params upgrades immediately even with no entry links
        assertEquals(
            canonicalMeshWAN,
            preferredUpgradedMeshAddress(legacyMeshWAN, null, null),
        )

        // Legacy bare mesh:// LAN-only upgrades to WAN-capable pebble://mesh/... when available
        assertEquals(
            canonicalMeshWAN,
            preferredUpgradedMeshAddress(legacyMeshLAN, listOf(canonicalMeshWAN), null),
        )

        // Legacy bare mesh:// LAN-only with no WAN candidates still upgrades prefix to pebble://mesh/...
        assertEquals(
            canonicalMeshLAN,
            preferredUpgradedMeshAddress(legacyMeshLAN, null, null),
        )
    }
}
