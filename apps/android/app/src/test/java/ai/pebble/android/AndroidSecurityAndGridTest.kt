package ai.pebble.android

import ai.pebble.android.data.ApiClient
import ai.pebble.android.data.CleartextHostPolicyInterceptor
import ai.pebble.android.data.DesktopTarget
import ai.pebble.android.data.HubException
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.SecureStore
import ai.pebble.android.data.SharedHttp
import ai.pebble.android.data.asDisplayString
import ai.pebble.android.data.asStringList
import ai.pebble.android.data.isCleartextHostAllowed
import ai.pebble.android.data.isCleartextUrlAllowed
import ai.pebble.android.data.sanitizeTempFileName
import ai.pebble.android.data.shouldRunBackgroundService
import ai.pebble.android.data.validateExternalHttpUrl
import ai.pebble.android.ui.desktop.DesktopStreamMeta
import ai.pebble.android.ui.desktop.GridServerEvent
import ai.pebble.android.ui.desktop.WS_GRID_FRAME_JPEG
import ai.pebble.android.ui.desktop.buildGridSubscribePayload
import ai.pebble.android.ui.desktop.computeH264MaxInputSize
import ai.pebble.android.ui.desktop.mapDesktopCanvasPoint
import ai.pebble.android.ui.desktop.parseGridBinaryFrame
import ai.pebble.android.ui.desktop.parseGridTextMessage
import kotlinx.serialization.json.jsonObject
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.Request
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import java.io.IOException
import java.net.UnknownServiceException
import java.security.KeyStoreException
import java.security.ProviderException
import java.security.UnrecoverableKeyException
import javax.crypto.AEADBadTagException
import javax.crypto.BadPaddingException

class AndroidSecurityAndGridTest {
    @Test
    fun desktopGridSubscribePayloadUsesMaxFps() {
        val raw = buildGridSubscribePayload(
            targets = listOf("local", "virtual:1", "node-a"),
            maxFps = 2,
            maxDim = 480,
        )
        val obj = HubJson.parseToJsonElement(raw).jsonObject
        assertEquals("subscribe", obj["type"]?.asDisplayString())
        assertEquals("2", obj["maxFps"]?.asDisplayString())
        assertEquals("480", obj["maxDim"]?.asDisplayString())
        assertNull("must not send legacy fps key", obj["fps"])
        assertEquals(listOf("local", "virtual:1", "node-a"), obj["targets"]?.asStringList())
    }

    @Test
    fun desktopGridTextMessagesParseSubscribedAndTargetState() {
        val sub = parseGridTextMessage(
            """{"type":"subscribed","version":3,"targets":["local","virtual:1"],"maxDim":640,"maxFps":2.0}""",
        ) as? GridServerEvent.Subscribed
        assertNotNull(sub)
        assertEquals(listOf("local", "virtual:1"), sub?.targets)
        assertEquals(3L, sub?.version)
        assertEquals(640, sub?.maxDim)
        assertEquals(2.0, sub?.maxFps ?: 0.0, 0.001)

        val st = parseGridTextMessage(
            """{"type":"target_state","target":"virtual:1","idx":1,"state":"frozen"}""",
        ) as? GridServerEvent.TargetState
        assertNotNull(st)
        assertEquals("virtual:1", st?.target)
        assertEquals("frozen", st?.state)
        assertEquals(1, st?.idx)

        assertNull(parseGridTextMessage("""{"type":"unknown"}"""))
        assertNull(parseGridTextMessage("not-json"))
    }

    @Test
    fun desktopGridBinaryFrameMatchesServerWireProtocol() {
        val targets = listOf("local", "virtual:1", "node-b")
        val jpeg = byteArrayOf(0xFF.toByte(), 0xD8.toByte(), 0xFF.toByte(), 0xE0.toByte(), 0x11, 0x22)

        val pkt1 = ByteArray(7 + jpeg.size)
        pkt1[0] = WS_GRID_FRAME_JPEG
        pkt1[1] = 1
        pkt1[2] = 0x00
        pkt1[3] = 0x00
        pkt1[4] = 0x00
        pkt1[5] = 0x01
        pkt1[6] = 0x02
        System.arraycopy(jpeg, 0, pkt1, 7, jpeg.size)

        val parsed1 = parseGridBinaryFrame(pkt1, targets)
        assertNotNull(parsed1)
        assertEquals(1, parsed1!!.targetIdx)
        assertEquals("virtual:1", parsed1.target)
        assertEquals(1L, parsed1.seq)
        assertEquals(2, parsed1.flags)
        assertEquals(7, parsed1.jpegOffset)
        assertEquals(jpeg.size, parsed1.jpegLength)
        assertArrayEquals(jpeg, pkt1.copyOfRange(parsed1.jpegOffset, parsed1.jpegOffset + parsed1.jpegLength))

        val pkt2 = ByteArray(7 + jpeg.size)
        pkt2[0] = WS_GRID_FRAME_JPEG
        pkt2[1] = 2
        pkt2[2] = 0x80.toByte()
        pkt2[3] = 0x00
        pkt2[4] = 0x01
        pkt2[5] = 0x05
        pkt2[6] = 0x00
        System.arraycopy(jpeg, 0, pkt2, 7, jpeg.size)

        val parsed2 = parseGridBinaryFrame(pkt2, targets)
        assertNotNull(parsed2)
        assertEquals("node-b", parsed2!!.target)
        assertEquals(0x80000105L, parsed2.seq)

        val badMagic = pkt1.copyOf().apply { this[0] = 0x11 }
        assertNull(parseGridBinaryFrame(badMagic, targets))

        val outOfBoundsIdx = pkt1.copyOf().apply { this[1] = 3 }
        assertNull(parseGridBinaryFrame(outOfBoundsIdx, targets))

        val headerOnly = pkt1.copyOfRange(0, 7)
        assertNull(parseGridBinaryFrame(headerOnly, targets))

        assertNull(parseGridBinaryFrame(pkt1, emptyList()))
    }

    @Test
    fun desktopTargetIsSleepingMatchesServerPowerStates() {
        assertTrue(DesktopTarget(id = "virtual:1", powerState = "frozen").isSleeping)
        assertTrue(DesktopTarget(id = "virtual:2", powerState = "stopped").isSleeping)
        assertFalse(DesktopTarget(id = "local", powerState = "running").isSleeping)
        assertFalse(DesktopTarget(id = "local", powerState = "awake").isSleeping)
        assertFalse(DesktopTarget(id = "local", powerState = "live").isSleeping)
        assertFalse(DesktopTarget(id = "local", powerState = "asleep").isSleeping)
        assertFalse(DesktopTarget(id = "local", powerState = "sleeping").isSleeping)
        assertFalse(DesktopTarget(id = "local", powerState = null).isSleeping)
    }

    @Test
    fun apiClientAttachesBearerOnlyForSameOriginAndRejectsCrossOriginWhenRequired() {
        val client = ApiClient(base = "https://hub.example:8443", token = "super-secret-token")

        val relReq = client.buildRequest("/api/media/m1", requireSameOrigin = true)
        assertEquals("https://hub.example:8443/api/media/m1", relReq.url.toString())
        assertEquals("Bearer super-secret-token", relReq.header("Authorization"))

        val sameAbsReq = client.buildRequest("https://hub.example:8443/api/media/m2", requireSameOrigin = true)
        assertEquals("https://hub.example:8443/api/media/m2", sameAbsReq.url.toString())
        assertEquals("Bearer super-secret-token", sameAbsReq.header("Authorization"))

        val defaultPortClient = ApiClient(base = "https://hub.example", token = "tok")
        val sameDefaultPort = defaultPortClient.buildRequest("https://hub.example:443/api/bots", requireSameOrigin = true)
        assertEquals("Bearer tok", sameDefaultPort.header("Authorization"))

        val crossOriginUrls = listOf(
            "https://evil.example:8443/api/media/x",
            "https://hub.example.evil.com:8443/api/media/x",
            "https://hub.example:9443/api/media/x",
            "http://hub.example:8443/api/media/x",
            "https://hub.example:8443@evil.example/api/media/x",
        )
        for (url in crossOriginUrls) {
            val req = client.buildRequest(url, requireSameOrigin = false)
            assertNull("Must not leak Bearer token to cross-origin URL: $url", req.header("Authorization"))

            try {
                client.buildRequest(url, requireSameOrigin = true)
                fail("Expected cross-origin rejection for: $url")
            } catch (e: HubException) {
                assertEquals(403, e.status)
                assertEquals("cross_origin_rejected", e.code)
            }
        }

        val invalidPaths = listOf("//evil.example/a", "file:///etc/passwd", "ftp://hub.example/a")
        for (bad in invalidPaths) {
            try {
                client.buildRequest(bad, requireSameOrigin = false)
                fail("Expected invalid path rejection for: $bad")
            } catch (_: HubException) {
            }
        }
    }

    @Test
    fun sanitizeTempFileNamePreventsDotTraversalAndSeparators() {
        assertEquals("report.pdf", sanitizeTempFileName("report.pdf"))
        assertEquals("report.pdf", sanitizeTempFileName("../../dir/report.pdf"))
        assertEquals("report.pdf", sanitizeTempFileName("C:\\Users\\test\\report.pdf"))
        assertEquals("file", sanitizeTempFileName("."))
        assertEquals("file", sanitizeTempFileName(".."))
        assertEquals("file", sanitizeTempFileName("..."))
        assertEquals("file", sanitizeTempFileName("/.."))
        assertEquals("file", sanitizeTempFileName("foo/.."))
        assertEquals("fallback.bin", sanitizeTempFileName("..", fallback = "fallback.bin"))
        assertEquals("file", sanitizeTempFileName("..", fallback = ".."))
        assertEquals("a_b.txt", sanitizeTempFileName("a\u0000b.txt"))
    }

    @Test
    fun validateExternalHttpUrlEnforcesStrictHttpHttpsAllowlist() {
        assertEquals("https://github.com/jarvisluk/pebble", validateExternalHttpUrl("https://github.com/jarvisluk/pebble"))
        assertEquals("http://127.0.0.1:3789/login", validateExternalHttpUrl("  http://127.0.0.1:3789/login  "))

        val rejected = listOf(
            null,
            "",
            "   ",
            "file:///etc/passwd",
            "intent://scan/#Intent;scheme=zxing;end",
            "javascript:alert(1)",
            "tel:+123456789",
            "ssh://user@host",
            "pebble://connect?link=http://evil.tld",
            "content://media/external/images/1",
        )
        for (bad in rejected) {
            assertNull("Expected external URL rejection for: $bad", validateExternalHttpUrl(bad))
        }
    }

    @Test
    fun secureStorePreservesEntriesOnTransientKeystoreErrors() {
        assertFalse(SecureStore.isIrrecoverableCorruption(KeyStoreException("keystore daemon busy")))
        assertFalse(SecureStore.isIrrecoverableCorruption(ProviderException("transient provider error")))
        assertFalse(SecureStore.isIrrecoverableCorruption(UnrecoverableKeyException("device locked")))
        assertFalse(SecureStore.isIrrecoverableCorruption(IOException("transient io")))
        assertFalse(SecureStore.isIrrecoverableCorruption(IllegalStateException("temporary state")))

        assertTrue(SecureStore.isIrrecoverableCorruption(AEADBadTagException("tag mismatch")))
        assertTrue(SecureStore.isIrrecoverableCorruption(BadPaddingException("corrupt block")))
        assertTrue(SecureStore.isIrrecoverableCorruption(IllegalArgumentException("bad base64")))
    }

    @Test
    fun cleartextHostPolicyAllowsLanTailscaleLoopbackAndRejectsPublicInternet() {
        val allowedHosts = listOf(
            "localhost",
            "dev.localhost",
            "127.0.0.1",
            "127.0.1.1",
            "::1",
            "[::1]",
            "10.0.2.2",
            "10.0.0.1",
            "10.255.255.254",
            "172.16.0.1",
            "172.31.255.254",
            "192.168.0.1",
            "192.168.1.42",
            "169.254.0.1",
            "169.254.169.254",
            "fe80::1",
            "febf::1234",
            "fe80::1%wlan0",
            "fc00::1",
            "fd7a:115c:a1e0::1",
            "100.64.0.1",
            "100.100.100.100",
            "100.127.255.254",
            "::ffff:192.168.1.5",
            "::ffff:100.64.0.2",
            "macbook.local",
            "dev.office.local.",
            "my-mac.tail12345.ts.net",
            "node.ts.net",
        )
        for (host in allowedHosts) {
            assertTrue("Expected cleartext HTTP allowed for private/local host: $host", isCleartextHostAllowed(host))
        }

        val rejectedHosts = listOf(
            "",
            "   ",
            "8.8.8.8",
            "1.1.1.1",
            "93.184.216.34",
            "0.0.0.0",
            "172.15.255.255",
            "172.32.0.1",
            "192.167.1.1",
            "192.169.1.1",
            "100.63.255.255",
            "100.128.0.1",
            "169.253.0.1",
            "169.255.0.1",
            "2001:4860:4860::8888",
            "2606:4700::1111",
            "::",
            "fe00::1",
            "fec0::1",
            "fbff::1",
            "::ffff:8.8.8.8",
            "example.com",
            "hub.example.com",
            "localhost.evil.com",
            "evil.local.example.com",
            "evil.ts.net.attacker.com",
            "evilts.net",
            "local",
            ".local",
            "ts.net",
            ".ts.net",
            "foo..local",
            "intranet",
        )
        for (host in rejectedHosts) {
            assertFalse("Expected cleartext HTTP rejected for public/invalid host: $host", isCleartextHostAllowed(host))
        }

        assertTrue(isCleartextUrlAllowed("https://hub.example.com/api/bots".toHttpUrl()))
        assertTrue(isCleartextUrlAllowed("https://8.8.8.8:8443/api/bots".toHttpUrl()))
        assertTrue(isCleartextUrlAllowed("http://192.168.1.50:3789/api/bots".toHttpUrl()))
        assertTrue(isCleartextUrlAllowed("http://100.88.1.2:3789/api/bots".toHttpUrl()))
        assertTrue(isCleartextUrlAllowed("http://studio.tail1234.ts.net:3789/api/bots".toHttpUrl()))
        assertFalse(isCleartextUrlAllowed("http://hub.example.com:3789/api/bots".toHttpUrl()))
        assertFalse(isCleartextUrlAllowed("http://8.8.8.8:3789/api/bots".toHttpUrl()))

        for (client in listOf(SharedHttp.apiClient, SharedHttp.longApiClient, SharedHttp.sseClient, SharedHttp.wsClient)) {
            assertTrue(client.interceptors.contains(CleartextHostPolicyInterceptor))
            assertTrue(client.networkInterceptors.contains(CleartextHostPolicyInterceptor))
            val req = Request.Builder().url("http://public.example.com:3789/api/bots").build()
            try {
                client.newCall(req).execute().close()
                fail("Expected UnknownServiceException for public cleartext HTTP")
            } catch (_: UnknownServiceException) {
            }
        }
    }

    @Test
    fun computeH264MaxInputSizeScalesForHighResAndLargeKeyframes() {
        assertEquals(1024 * 1024, computeH264MaxInputSize(1280, 720, 64 * 1024))
        assertEquals(1920 * 1080, computeH264MaxInputSize(1920, 1080, 200 * 1024))
        assertEquals(3840 * 2160, computeH264MaxInputSize(3840, 2160, 500 * 1024))
        assertEquals(4 * 1024 * 1024, computeH264MaxInputSize(1280, 720, 2 * 1024 * 1024))
        assertEquals(16 * 1024 * 1024, computeH264MaxInputSize(7680, 4320, 12 * 1024 * 1024))
    }

    @Test
    fun mapDesktopCanvasPointHandlesLetterboxRejectionAndDragClamp() {
        val meta = DesktopStreamMeta(
            imageWidth = 1920.0,
            imageHeight = 1080.0,
            logicalX = 100.0,
            logicalY = 50.0,
            logicalWidth = 1440.0,
            logicalHeight = 900.0,
        )

        val center = mapDesktopCanvasPoint(500f, 500f, 1000f, 1000f, meta, clamp = false)
        assertNotNull(center)
        assertEquals(100.0 + 720.0, center!!.first, 0.5)
        assertEquals(50.0 + 450.0, center.second, 0.5)

        assertNull(mapDesktopCanvasPoint(500f, 10f, 1000f, 1000f, meta, clamp = false))
        assertNull(mapDesktopCanvasPoint(500f, 990f, 1000f, 1000f, meta, clamp = false))

        val topClamped = mapDesktopCanvasPoint(500f, 10f, 1000f, 1000f, meta, clamp = true)
        assertNotNull(topClamped)
        assertEquals(100.0 + 720.0, topClamped!!.first, 0.5)
        assertEquals(50.0, topClamped.second, 0.5)

        val bottomClamped = mapDesktopCanvasPoint(1200f, 990f, 1000f, 1000f, meta, clamp = true)
        assertNotNull(bottomClamped)
        assertEquals(100.0 + 1440.0, bottomClamped!!.first, 0.5)
        assertEquals(50.0 + 900.0, bottomClamped.second, 0.5)

        val rotated = mapDesktopCanvasPoint(960f, 540f, 1920f, 1080f, meta, clamp = false)
        assertNotNull(rotated)
        assertEquals(100.0 + 720.0, rotated!!.first, 0.5)
        assertEquals(50.0 + 450.0, rotated.second, 0.5)
    }

    @Test
    fun shouldRunBackgroundServiceRequiresBackgroundConnectedAndBusy() {
        assertTrue(shouldRunBackgroundService(inForeground = false, isConnected = true, busyCount = 1))
        assertTrue(shouldRunBackgroundService(inForeground = false, isConnected = true, busyCount = 3))
        assertFalse(shouldRunBackgroundService(inForeground = true, isConnected = true, busyCount = 2))
        assertFalse(shouldRunBackgroundService(inForeground = false, isConnected = false, busyCount = 2))
        assertFalse(shouldRunBackgroundService(inForeground = false, isConnected = true, busyCount = 0))
        assertFalse(shouldRunBackgroundService(inForeground = true, isConnected = false, busyCount = 0))
    }
}
