package ai.pebble.android.data

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class CellularConnectTest {
    @Test
    fun detectsPrivateLanOnlyMeshLinks() {
        val peer = "e36449b4788556698260e35d8de8c049f8ffa91ec9e3f1954bc7fbdc0a398c9c"
        assertTrue(isPrivateLanOnlyMeshLink("mesh://$peer@192.168.31.86:4433"))
        assertTrue(isPrivateLanOnlyMeshLink("mesh://$peer@192.168.31.86:4433?addr=192.168.31.186%3A4433"))
        assertTrue(isPrivateLanOnlyMeshLink("mesh://$peer@10.0.0.5:4433?addr=172.16.0.10:4433"))
        // Tailscale CGNAT 100.64.0.0/10 is unreachable on pure cellular (no VPN)
        assertTrue(isPrivateLanOnlyMeshLink("mesh://$peer@100.119.227.117:43237"))
        assertTrue(isPrivateLanOnlyMeshLink("mesh://$peer@100.103.254.44:62554"))
        // Public IPv4 outside 100.64.0.0/10 -> NOT private
        assertFalse(isPrivateLanOnlyMeshLink("mesh://$peer@100.128.0.1:43237"))

        // Public IPv6 WAN address present -> NOT LAN-only
        assertFalse(
            isPrivateLanOnlyMeshLink(
                "mesh://$peer@192.168.31.86:4433?addr=%5B2409%3A8a55%3A2a2%3Ab930%3A%3A264%5D%3A4433"
            )
        )
        // Tailcat or relay underlay present -> NOT LAN-only
        assertFalse(isPrivateLanOnlyMeshLink("mesh://$peer@192.168.31.86:4433?tailcat=tcp123"))
        assertFalse(isPrivateLanOnlyMeshLink("mesh://$peer@192.168.31.86:4433?relay=wss://relay.example"))
        // Non-mesh URL -> false
        assertFalse(isPrivateLanOnlyMeshLink("http://192.168.31.86:3789"))
    }
}
