package ai.pebble.android.data

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class TailscaleWanEnhanceTest {

    @Test
    fun tailscaleHttpEndpointClassificationCoversTailscaleAndNonTailscaleControl() {
        // Tailscale endpoints (CGNAT 100.64.0.0/10 and MagicDNS *.ts.net)
        assertTrue(isTailscaleHTTPEndpoint("http://100.64.0.1:3789"))
        assertTrue(isTailscaleHTTPEndpoint("http://100.119.227.117:3789"))
        assertTrue(isTailscaleHTTPEndpoint("https://predator.tail123.ts.net"))
        assertTrue(isTailscaleHTTPEndpoint("http://mac-mini.example.ts.net:3789"))

        // Non-Tailscale control paths (LAN, loopback, public WAN, adjacent non-CGNAT IPs)
        assertFalse(isTailscaleHTTPEndpoint("http://127.0.0.1:3789"))
        assertFalse(isTailscaleHTTPEndpoint("http://192.168.1.42:3789"))
        assertFalse(isTailscaleHTTPEndpoint("http://10.0.0.5:3789"))
        assertFalse(isTailscaleHTTPEndpoint("http://172.16.0.10:3789"))
        assertFalse(isTailscaleHTTPEndpoint("http://100.63.255.255:3789"))
        assertFalse(isTailscaleHTTPEndpoint("http://100.128.0.1:3789"))
        assertFalse(isTailscaleHTTPEndpoint("https://pebble.example.com"))
    }

    @Test
    fun hostAndMobileTailscaleModelsDecodeAccountAndSystemFields() {
        val hostJson = """
            {
              "mode": "system",
              "installed": true,
              "enabled": true,
              "state": "running",
              "hostname": "predator",
              "dnsName": "predator.tail123.ts.net",
              "ip": "100.119.227.117",
              "tailnet": "example.ts.net",
              "account": "alice@example.com",
              "link": "tailscale://predator.tail123.ts.net:3789",
              "installUrl": "https://tailscale.com/download"
            }
        """.trimIndent()
        val host = HubJson.decodeFromString<HostTailscaleStatus>(hostJson)
        assertEquals("system", host.mode)
        assertEquals(true, host.installed)
        assertEquals("running", host.state)
        assertEquals("alice@example.com", host.account)
        assertEquals("https://tailscale.com/download", host.installUrl)

        val mobileJson = """
            {
              "state": "running",
              "tailnet": "example.ts.net",
              "account": "alice@example.com"
            }
        """.trimIndent()
        val mobile = HubJson.decodeFromString<MobileTailscaleStatus>(mobileJson)
        assertEquals("running", mobile.state)
        assertEquals("alice@example.com", mobile.account)
        assertNull(mobile.peers)
    }
}
