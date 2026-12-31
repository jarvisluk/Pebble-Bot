package ai.pebble.android
import ai.pebble.android.data.CleartextHostPolicyInterceptor; import ai.pebble.android.data.DesktopTarget; import ai.pebble.android.data.HubJson; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.ServerInfo; import ai.pebble.android.data.SharedHttp; import ai.pebble.android.data.asDisplayString; import ai.pebble.android.i18n.enStrings; import ai.pebble.android.i18n.zhStrings; import ai.pebble.android.ui.desktop.DesktopControlInputEvent; import ai.pebble.android.ui.desktop.DesktopControlMessage; import ai.pebble.android.ui.desktop.DesktopSessionFsm; import ai.pebble.android.ui.desktop.DesktopSessionState; import ai.pebble.android.ui.desktop.DesktopStreamMeta; import ai.pebble.android.ui.desktop.DesktopTransportTier; import ai.pebble.android.ui.desktop.DesktopV2Protocol; import ai.pebble.android.ui.desktop.GridServerEvent; import ai.pebble.android.ui.desktop.buildControlBlurJson
import ai.pebble.android.ui.desktop.buildControlClipboardSetJson
import ai.pebble.android.ui.desktop.buildControlCurtainJson
import ai.pebble.android.ui.desktop.buildControlInputJson
import ai.pebble.android.ui.desktop.buildControlPingJson
import ai.pebble.android.ui.desktop.buildControlRefreshStreamJson
import ai.pebble.android.ui.desktop.buildControlReleaseAllJson
import ai.pebble.android.ui.desktop.buildControlResizeDisplayJson
import ai.pebble.android.ui.desktop.buildControlSessionOptionsJson
import ai.pebble.android.ui.desktop.buildControlSwitchDisplayJson
import ai.pebble.android.ui.desktop.buildControlTypeTextJson
import ai.pebble.android.ui.desktop.buildControlWakeUnlockJson
import ai.pebble.android.ui.desktop.computeControlRttMs
import ai.pebble.android.ui.desktop.mapDesktopCanvasPointFull
import ai.pebble.android.ui.desktop.parseControlTextMessage; import ai.pebble.android.ui.desktop.parseGridTextMessage; import kotlinx.serialization.json.JsonArray; import kotlinx.serialization.json.JsonObject; import kotlinx.serialization.json.booleanOrNull; import kotlinx.serialization.json.doubleOrNull; import kotlinx.serialization.json.intOrNull; import kotlinx.serialization.json.jsonArray; import kotlinx.serialization.json.jsonObject; import kotlinx.serialization.json.jsonPrimitive; import kotlinx.serialization.json.longOrNull; import org.junit.Assert.assertArrayEquals; import org.junit.Assert.assertEquals; import org.junit.Assert.assertFalse; import org.junit.Assert.assertNotNull; import org.junit.Assert.assertNull; import org.junit.Assert.assertTrue; import org.junit.Test; import java.io.File; import java.nio.ByteBuffer
class DesktopV2ConformanceTest {
    private fun hexToBytes(hex: String): ByteArray { val clean = hex.replace(Regex("\\s+"), ""); assertEquals("hex length must be even", 0, clean.length % 2); val out = ByteArray(clean.length / 2); for (i in out.indices) { out[i] = clean.substring(i * 2, i * 2 + 2).toInt(16).toByte() }; return out }; private fun findTestdataDir(): File? { var dir: File? = File(System.getProperty("user.dir") ?: ".").absoluteFile; repeat(8) { val candidate = File(dir, "testdata/desktop_v2"); if (candidate.isDirectory) return candidate; dir = dir?.parentFile }; return null }
    @Test fun golden86ByteCodecConfigMatchesSpecByteForByte() {
        val goldenHex = """
            02 01 01 02
            00 01 00 00
            00 00 00 00 00 0F 42 40
            00 00 00 01
            00 00 00 32
            07 80 04 38
            07 80 04 38
            00 00 00 00
            0B 61 76 63 31 2E 36 34 30 30 32 38
            00 14 01 64 00 28 FF E1 00 05 67 64 00 28 AC 01 00 04 68 CE 38 80
            02
            07 00 05 67 64 00 28 AC
            08 00 04 68 CE 38 80
        """.trimIndent()
        val raw = hexToBytes(goldenHex); assertEquals(86, raw.size); val hdr = DesktopV2Protocol.parseHeader(raw); assertNotNull(hdr)
        hdr!!
        assertEquals(0x02, hdr.ver); assertEquals(DesktopV2Protocol.MSG_TYPE_CODEC_CONFIG, hdr.msgType); assertEquals(DesktopV2Protocol.CODEC_H264, hdr.codec); assertEquals(DesktopV2Protocol.FLAG_CONFIG_CHANGED, hdr.flags); assertTrue(hdr.isConfigChanged); assertFalse(hdr.isKey); assertEquals(1, hdr.streamEpoch); assertEquals(0, hdr.reserved); assertEquals(1_000_000L, hdr.ptsUs); assertEquals(1L, hdr.seq); assertEquals(50L, hdr.payloadLen); assertEquals(1920, hdr.width); assertEquals(1080, hdr.height); assertEquals(1920, hdr.logicalW); assertEquals(1080, hdr.logicalH); assertEquals(0, hdr.logicalX); assertEquals(0, hdr.logicalY); val cfg = DesktopV2Protocol.parseCodecConfig(raw, DesktopV2Protocol.HEADER_SIZE, hdr.payloadLen.toInt()); assertNotNull(cfg)
        cfg!!
        assertEquals("avc1.640028", cfg.codecStr); assertEquals(20, cfg.description.size); assertArrayEquals(hexToBytes("01 64 00 28 FF E1 00 05 67 64 00 28 AC 01 00 04 68 CE 38 80"), cfg.description); assertEquals(2, cfg.paramSets.size); assertEquals(7, cfg.paramSets[0].nalType); assertArrayEquals(hexToBytes("67 64 00 28 AC"), cfg.sps); assertEquals(8, cfg.paramSets[1].nalType); assertArrayEquals(hexToBytes("68 CE 38 80"), cfg.pps); val csd = DesktopV2Protocol.buildMediaCodecCsd(cfg, isHevc = false); assertNotNull(csd); assertArrayEquals(hexToBytes("00 00 00 01 67 64 00 28 AC"), csd!!.first); assertArrayEquals(hexToBytes("00 00 00 01 68 CE 38 80"), csd.second)
    }
    @Test fun headerHandlesNegativeLogicalCoordsAndUnsignedSeq() {
        val jpeg = byteArrayOf(0xFF.toByte(), 0xD8.toByte(), 0xFF.toByte(), 0xD9.toByte()); val raw = ByteArray(DesktopV2Protocol.HEADER_SIZE + jpeg.size)
        raw[0] = 0x02
        raw[1] = DesktopV2Protocol.MSG_TYPE_STILL_JPEG.toByte()
        raw[2] = DesktopV2Protocol.CODEC_JPEG.toByte()
        raw[3] = (DesktopV2Protocol.FLAG_KEY or DesktopV2Protocol.FLAG_REMOTE_FALLBACK or DesktopV2Protocol.FLAG_IDLE_HEARTBEAT).toByte()
        raw[4] = 0x00; raw[5] = 0x02; raw[6] = 0x12; raw[7] = 0x34
        raw[13] = 0x2D; raw[14] = 0xC6.toByte(); raw[15] = 0xC0.toByte()
        raw[16] = 0x80.toByte(); raw[17] = 0x00; raw[18] = 0x00; raw[19] = 0x05
        raw[23] = 0x04
        raw[24] = 0x05; raw[25] = 0x00; raw[26] = 0x02; raw[27] = 0xD0.toByte()
        raw[28] = 0x0A; raw[29] = 0x00; raw[30] = 0x05; raw[31] = 0xA0.toByte()
        raw[32] = 0xF8.toByte(); raw[33] = 0x80.toByte()
        raw[34] = 0xFF.toByte(); raw[35] = 0x88.toByte()
        System.arraycopy(jpeg, 0, raw, 36, jpeg.size); val hdr = DesktopV2Protocol.parseHeader(raw); assertNotNull(hdr)
        hdr!!
        assertEquals(DesktopV2Protocol.MSG_TYPE_STILL_JPEG, hdr.msgType); assertEquals(DesktopV2Protocol.CODEC_JPEG, hdr.codec); assertTrue(hdr.isKey); assertTrue(hdr.isRemoteFallback); assertTrue(hdr.isIdleHeartbeat); assertEquals(0x80000005L, hdr.seq); assertEquals(-1920, hdr.logicalX); assertEquals(-120, hdr.logicalY); val meta = hdr.toStreamMeta(); assertNotNull(meta); assertEquals(1280.0, meta!!.imageWidth, 0.001); assertEquals(720.0, meta.imageHeight, 0.001); assertEquals(-1920.0, meta.logicalX, 0.001); assertEquals(-120.0, meta.logicalY, 0.001); assertEquals(2560.0, meta.logicalWidth, 0.001); assertEquals(1440.0, meta.logicalHeight, 0.001)
    }
    @Test fun avccHvccInPlaceAndByteBufferAnnexBConversion() {
        val avcc = hexToBytes("00 00 00 03 06 05 01 00 00 00 05 65 88 84 21 A0"); val expectedAnnexB = hexToBytes("00 00 00 01 06 05 01 00 00 00 01 65 88 84 21 A0"); val dst = ByteBuffer.allocate(avcc.size); val written = DesktopV2Protocol.writeLengthPrefixedAsAnnexB(avcc, 0, avcc.size, dst); assertEquals(avcc.size, written); assertArrayEquals(expectedAnnexB, dst.array()); val inPlace = avcc.copyOf(); val nalCount = DesktopV2Protocol.convertLengthPrefixedToAnnexBInPlace(inPlace); assertEquals(2, nalCount); assertArrayEquals(expectedAnnexB, inPlace); val truncated = hexToBytes("00 00 00 03 06 05 01 00 00 00 09 65 88"); val truncatedOrig = truncated.copyOf(); assertEquals(-1, DesktopV2Protocol.convertLengthPrefixedToAnnexBInPlace(truncated)); assertArrayEquals("malformed buffer must not be partially mutated", truncatedOrig, truncated); val zeroLen = hexToBytes("00 00 00 00 65"); assertEquals(-1, DesktopV2Protocol.convertLengthPrefixedToAnnexBInPlace(zeroLen)); val tooSmallDst = ByteBuffer.allocate(avcc.size - 1); assertEquals(-1, DesktopV2Protocol.writeLengthPrefixedAsAnnexB(avcc, 0, avcc.size, tooSmallDst))
    }
    @Test fun rejectsMalformedHeadersAndCodecConfigs() {
        assertNull(DesktopV2Protocol.parseHeader(ByteArray(35))); assertNull(DesktopV2Protocol.parseHeader(ByteArray(0))); val validBase = ByteArray(40)
        validBase[0] = 0x02
        validBase[1] = DesktopV2Protocol.MSG_TYPE_VIDEO_FRAME.toByte()
        validBase[2] = DesktopV2Protocol.CODEC_H264.toByte()
        validBase[23] = 0x04
        assertNotNull(DesktopV2Protocol.parseHeader(validBase)); assertNull(DesktopV2Protocol.parseHeader(validBase.copyOf().apply { this[0] = 0x01 })); assertNull(DesktopV2Protocol.parseHeader(validBase.copyOf().apply { this[0] = 0x03 })); assertNull(DesktopV2Protocol.parseHeader(validBase.copyOf().apply { this[1] = 0x00 })); assertNull(DesktopV2Protocol.parseHeader(validBase.copyOf().apply { this[1] = 0x04 })); assertNull(DesktopV2Protocol.parseHeader(validBase.copyOf().apply { this[1] = 0x11 })); assertNull(DesktopV2Protocol.parseHeader(validBase.copyOf().apply { this[2] = 0x00 })); assertNull(DesktopV2Protocol.parseHeader(validBase.copyOf().apply { this[2] = DesktopV2Protocol.CODEC_JPEG.toByte() })); assertNull(DesktopV2Protocol.parseHeader(validBase.copyOf().apply { this[1] = DesktopV2Protocol.MSG_TYPE_STILL_JPEG.toByte(); this[2] = DesktopV2Protocol.CODEC_H264.toByte() })); assertNull(DesktopV2Protocol.parseHeader(validBase.copyOf().apply { this[23] = 0x05 })); assertNull(DesktopV2Protocol.parseHeader(validBase.copyOf().apply { this[23] = 0x03 })); assertNull(DesktopV2Protocol.parseCodecConfig(byteArrayOf(0x05, 0x61, 0x62), 0, 3)); val trailingGarbage = hexToBytes("0B 61 76 63 31 2E 36 34 30 30 32 38 00 00 01 07 00 02 67 64 FF"); assertNull(DesktopV2Protocol.parseCodecConfig(trailingGarbage, 0, trailingGarbage.size))
    }
    @Test fun hevcCodecConfigBuildsSingleCombinedCsd0() { val payload = hexToBytes("10 68 76 63 31 2E 31 2E 36 2E 4C 31 32 30 2E 39 30 " + "00 00 " + "03 " + "20 00 02 40 01 " + "21 00 02 42 01 " + "22 00 02 44 01"); val cfg = DesktopV2Protocol.parseCodecConfig(payload, 0, payload.size); assertNotNull(cfg); cfg!!; assertEquals("hvc1.1.6.L120.90", cfg.codecStr); val csd = DesktopV2Protocol.buildMediaCodecCsd(cfg, isHevc = true); assertNotNull(csd); assertArrayEquals(hexToBytes("00 00 00 01 40 01 00 00 00 01 42 01 00 00 00 01 44 01"), csd!!.first); assertNull(csd.second) }
    @Test fun all13ErrorCodesAnd22NewBilingualKeysMatchTable44() {
        val expectedErrorMap = mapOf("screen_recording_denied" to "deskScreenRecordingDenied", "accessibility_denied" to "deskAccessibilityDenied", "capture_stalled" to "deskCaptureStalled", "capture_interrupted" to "deskCaptureInterrupted", "stream_timeout" to "deskStreamTimeout", "decoder_failed" to "deskDecoderFailed", "target_offline" to "deskTargetOffline", "input_disabled" to "deskInputDisabled", "input_overloaded" to "deskInputOverloaded", "too_many_viewers" to "deskTooManyViewers", "unsupported_slot" to "deskUnsupportedSlot", "peer_view_disabled" to "deskPeerViewDisabled", "peer_control_disabled" to "deskPeerControlDisabled", "self_control_blocked" to "deskSelfControlBlocked"); assertEquals(14, expectedErrorMap.size)
        for ((code, key) in expectedErrorMap) { assertEquals("error code $code mapping", key, DesktopV2Protocol.errorI18nKey(code)); assertTrue("enStrings missing $key", !enStrings[key].isNullOrBlank()); assertTrue("zhStrings missing $key", !zhStrings[key].isNullOrBlank()) }; val all22NewKeys = listOf("deskAccessibilityDenied", "deskCaptureStalled", "deskCaptureInterrupted", "deskStreamTimeout", "deskDecoderFailed", "deskTargetOffline", "deskInputDisabled", "deskInputOverloaded", "deskTooManyViewers", "deskUnsupportedSlot", "deskPeerViewDisabled", "deskPeerControlDisabled", "deskStateConnecting", "deskStateWaitingFrame", "deskStateReconnecting", "deskStatePaused", "deskSwitchCompat", "deskRestartToApplyPerm", "deskInputTrackpad", "deskInputDirectTouch", "deskLockCanvas", "deskCaptureShortcuts"); assertEquals(22, all22NewKeys.size); for (k in all22NewKeys) { assertTrue("enStrings missing $k", !enStrings[k].isNullOrBlank()); assertTrue("zhStrings missing $k", !zhStrings[k].isNullOrBlank()) }; assertEquals("Android EN and ZH dictionaries must have identical key sets", enStrings.keys, zhStrings.keys)
    }
    @Test fun controlProtocolMessagesParseAndSerializeCleanly() {
        val hello = parseControlTextMessage(
            """
            {
              "type": "hello",
              "target": "local",
              "canonicalTarget": "host:macbook-pro",
              "platform": "darwin",
              "targetState": "live",
              "displayMetrics": {
                "logicalX": 0, "logicalY": 0,
                "logicalWidth": 1512, "logicalHeight": 982,
                "pixelWidth": 3024, "pixelHeight": 1964
              },
              "inputEnabled": true,
              "permissions": {"screenRecording": "granted", "accessibility": "denied"},
              "screen": {"target": "local", "owner": "idle"}
            }
            """.trimIndent(),
        ) as? DesktopControlMessage.Hello
        assertNotNull(hello); assertEquals("host:macbook-pro", hello!!.canonicalTarget); assertEquals(1512.0, hello.displayMetrics?.logicalWidth ?: 0.0, 0.001); assertEquals("granted", hello.permissions.screenRecording); assertEquals("denied", hello.permissions.accessibility); assertEquals("idle", hello.screenOwner)
        val ackErr = parseControlTextMessage(
            """{"type":"input_ack","id":43,"ok":false,"code":"accessibility_denied","error":"macOS Accessibility permission is required"}""",
        ) as? DesktopControlMessage.InputAck
        assertNotNull(ackErr); assertEquals(43L, ackErr!!.id); assertFalse(ackErr.ok); assertEquals("accessibility_denied", ackErr.code)
        val metrics = parseControlTextMessage(
            """{"type":"display_metrics","logicalX":-1440,"logicalY":0,"logicalWidth":1440,"logicalHeight":900,"pixelWidth":2880,"pixelHeight":1800}""",
        ) as? DesktopControlMessage.DisplayMetrics
        assertNotNull(metrics); assertEquals(-1440.0, metrics!!.metrics.logicalX, 0.001); val inputJson = buildControlInputJson(42L, DesktopControlInputEvent(kind = "click", nx = 0.5, ny = 0.25, x = 756.0, y = 245.5, button = "left", clickCount = 1, meta = true)); val obj = HubJson.parseToJsonElement(inputJson).jsonObject; assertEquals("input", obj["type"]?.asDisplayString()); assertEquals(42L, obj["id"]?.jsonPrimitive?.longOrNull); val ev = obj["event"]!!.jsonObject; assertEquals("click", ev["kind"]?.asDisplayString()); assertEquals("left", ev["button"]?.asDisplayString()); assertEquals(1, ev["clickCount"]?.jsonPrimitive?.intOrNull); assertEquals(true, ev["meta"]?.jsonPrimitive?.booleanOrNull)
        assertEquals("""{"type":"blur"}""", buildControlBlurJson())
        val pingObj = HubJson.parseToJsonElement(buildControlPingJson(1733180000000L)).jsonObject; assertEquals("ping", pingObj["type"]?.asDisplayString()); assertEquals(1733180000000L, pingObj["ts"]?.jsonPrimitive?.longOrNull)

        // Triple-click, X1/X2 buttons, 2D wheel scroll, and hardware keydown/keyup wire conformance
        val tripleEv = HubJson.parseToJsonElement(
            buildControlInputJson(43L, DesktopControlInputEvent(kind = "click", nx = 0.25, ny = 0.75, x = 378.0, y = 736.5, button = "left", clickCount = 3)),
        ).jsonObject["event"]!!.jsonObject
        assertEquals("click", tripleEv["kind"]?.asDisplayString())
        assertEquals(3, tripleEv["clickCount"]?.jsonPrimitive?.intOrNull)

        val x1Down = HubJson.parseToJsonElement(
            buildControlInputJson(44L, DesktopControlInputEvent(kind = "down", nx = 0.5, ny = 0.5, button = "x1", clickCount = 1)),
        ).jsonObject["event"]!!.jsonObject
        assertEquals("down", x1Down["kind"]?.asDisplayString())
        assertEquals("x1", x1Down["button"]?.asDisplayString())

        val x2Up = HubJson.parseToJsonElement(
            buildControlInputJson(45L, DesktopControlInputEvent(kind = "up", nx = 0.5, ny = 0.5, button = "x2", clickCount = 1)),
        ).jsonObject["event"]!!.jsonObject
        assertEquals("up", x2Up["kind"]?.asDisplayString())
        assertEquals("x2", x2Up["button"]?.asDisplayString())

        val wheel2d = HubJson.parseToJsonElement(
            buildControlInputJson(46L, DesktopControlInputEvent(kind = "wheel", nx = 0.4, ny = 0.6, dx = -48.0, dy = 96.0)),
        ).jsonObject["event"]!!.jsonObject
        assertEquals("wheel", wheel2d["kind"]?.asDisplayString())
        assertEquals(-48.0, wheel2d["dx"]?.jsonPrimitive?.doubleOrNull ?: 0.0, 0.001)
        assertEquals(96.0, wheel2d["dy"]?.jsonPrimitive?.doubleOrNull ?: 0.0, 0.001)

        val keyDown = HubJson.parseToJsonElement(
            buildControlInputJson(47L, DesktopControlInputEvent(kind = "keydown", key = "Delete", code = "Delete", ctrl = true, alt = true)),
        ).jsonObject["event"]!!.jsonObject
        assertEquals("keydown", keyDown["kind"]?.asDisplayString())
        assertEquals("Delete", keyDown["code"]?.asDisplayString())
        assertEquals(true, keyDown["ctrl"]?.jsonPrimitive?.booleanOrNull)
        assertEquals(true, keyDown["alt"]?.jsonPrimitive?.booleanOrNull)

        // Multi-monitor, cursor shape, image clipboard, relative mouse, gestures, stylus, resize, curtain, session_options, wake_unlock
        val helloMulti = parseControlTextMessage(
            """
            {
              "type": "hello",
              "target": "local",
              "displays": [
                {"id":"disp-1","name":"Built-in Retina","width":3024,"height":1964,"primary":true},
                {"id":"disp-2","name":"Studio Display","width":5120,"height":2880,"primary":false}
              ],
              "activeDisplayId": "disp-2",
              "curtain": true,
              "lockOnDisconnect": true
            }
            """.trimIndent(),
        ) as? DesktopControlMessage.Hello
        assertNotNull(helloMulti)
        assertEquals(2, helloMulti!!.displays.size)
        assertEquals("disp-2", helloMulti.activeDisplayId)
        assertTrue(helloMulti.curtain)
        assertTrue(helloMulti.lockOnDisconnect)

        val cursorMsg = parseControlTextMessage("""{"type":"cursor_shape","shape":"ew-resize"}""") as? DesktopControlMessage.CursorShape
        assertNotNull(cursorMsg)
        assertEquals("ew-resize", cursorMsg!!.shape)

        val clipImg = parseControlTextMessage(
            """{"type":"clipboard_data","id":9,"ok":true,"mime":"image/png","imageBase64":"iVBORw0KGgo="}""",
        ) as? DesktopControlMessage.ClipboardData
        assertNotNull(clipImg)
        assertEquals("image/png", clipImg!!.mime)
        assertEquals("iVBORw0KGgo=", clipImg.imageBase64)

        val switchDispObj = HubJson.parseToJsonElement(buildControlSwitchDisplayJson(50L, "disp-2")).jsonObject
        assertEquals("switch_display", switchDispObj["type"]?.asDisplayString())
        assertEquals(50L, switchDispObj["id"]?.jsonPrimitive?.longOrNull)
        assertEquals("disp-2", switchDispObj["displayId"]?.asDisplayString())

        val resizeObj = HubJson.parseToJsonElement(buildControlResizeDisplayJson(51L, 1920, 1080, 2.0)).jsonObject
        assertEquals("resize_display", resizeObj["type"]?.asDisplayString())
        assertEquals(1920, resizeObj["width"]?.jsonPrimitive?.intOrNull)
        assertEquals(1080, resizeObj["height"]?.jsonPrimitive?.intOrNull)
        assertEquals(2.0, resizeObj["scale"]?.jsonPrimitive?.doubleOrNull ?: 0.0, 0.001)

        val curtainObj = HubJson.parseToJsonElement(buildControlCurtainJson(52L, true)).jsonObject
        assertEquals("curtain", curtainObj["type"]?.asDisplayString())
        assertEquals(true, curtainObj["enabled"]?.jsonPrimitive?.booleanOrNull)

        val sessOptObj = HubJson.parseToJsonElement(buildControlSessionOptionsJson(53L, true)).jsonObject
        assertEquals("session_options", sessOptObj["type"]?.asDisplayString())
        assertEquals(true, sessOptObj["lockOnDisconnect"]?.jsonPrimitive?.booleanOrNull)

        val wakeObj = HubJson.parseToJsonElement(buildControlWakeUnlockJson(54L)).jsonObject
        assertEquals("wake_unlock", wakeObj["type"]?.asDisplayString())
        assertEquals(54L, wakeObj["id"]?.jsonPrimitive?.longOrNull)

        val clipSetImgObj = HubJson.parseToJsonElement(
            buildControlClipboardSetJson(55L, mime = "image/png", imageBase64 = "iVBORw0KGgo="),
        ).jsonObject
        assertEquals("clipboard_set", clipSetImgObj["type"]?.asDisplayString())
        assertEquals("image/png", clipSetImgObj["mime"]?.asDisplayString())
        assertEquals("iVBORw0KGgo=", clipSetImgObj["imageBase64"]?.asDisplayString())

        val relMoveEv = HubJson.parseToJsonElement(
            buildControlInputJson(56L, DesktopControlInputEvent(kind = "move", relative = true, dx = 12.5, dy = -4.0)),
        ).jsonObject["event"]!!.jsonObject
        assertEquals("move", relMoveEv["kind"]?.asDisplayString())
        assertEquals(true, relMoveEv["relative"]?.jsonPrimitive?.booleanOrNull)
        assertEquals(12.5, relMoveEv["dx"]?.jsonPrimitive?.doubleOrNull ?: 0.0, 0.001)
        assertEquals(-4.0, relMoveEv["dy"]?.jsonPrimitive?.doubleOrNull ?: 0.0, 0.001)

        val gestureEv = HubJson.parseToJsonElement(
            buildControlInputJson(57L, DesktopControlInputEvent(kind = "gesture", gesture = "pinch", scale = 1.25)),
        ).jsonObject["event"]!!.jsonObject
        assertEquals("gesture", gestureEv["kind"]?.asDisplayString())
        assertEquals("pinch", gestureEv["gesture"]?.asDisplayString())
        assertEquals(1.25, gestureEv["scale"]?.jsonPrimitive?.doubleOrNull ?: 0.0, 0.001)

        val stylusEv = HubJson.parseToJsonElement(
            buildControlInputJson(
                58L,
                DesktopControlInputEvent(
                    kind = "down",
                    nx = 0.5,
                    ny = 0.5,
                    button = "left",
                    pressure = 0.8,
                    tiltX = 0.25,
                    tiltY = -0.15,
                    pointerType = "pen",
                ),
            ),
        ).jsonObject["event"]!!.jsonObject
        assertEquals("pen", stylusEv["pointerType"]?.asDisplayString())
        assertEquals(0.8, stylusEv["pressure"]?.jsonPrimitive?.doubleOrNull ?: 0.0, 0.001)
        assertEquals(0.25, stylusEv["tiltX"]?.jsonPrimitive?.doubleOrNull ?: 0.0, 0.001)
        assertEquals(-0.15, stylusEv["tiltY"]?.jsonPrimitive?.doubleOrNull ?: 0.0, 0.001)

        // v3 control protocol: type_text, release_all, refresh_stream, and pong RTT parsing
        val typeTextObj = HubJson.parseToJsonElement(buildControlTypeTextJson(59L, "hello 世界 123")).jsonObject
        assertEquals("type_text", typeTextObj["type"]?.asDisplayString())
        assertEquals(59L, typeTextObj["id"]?.jsonPrimitive?.longOrNull)
        assertEquals("hello 世界 123", typeTextObj["text"]?.asDisplayString())

        val releaseAllObj = HubJson.parseToJsonElement(buildControlReleaseAllJson(60L)).jsonObject
        assertEquals("release_all", releaseAllObj["type"]?.asDisplayString())
        assertEquals(60L, releaseAllObj["id"]?.jsonPrimitive?.longOrNull)

        val refreshStreamObj = HubJson.parseToJsonElement(buildControlRefreshStreamJson(61L)).jsonObject
        assertEquals("refresh_stream", refreshStreamObj["type"]?.asDisplayString())
        assertEquals(61L, refreshStreamObj["id"]?.jsonPrimitive?.longOrNull)

        val pongMsg = parseControlTextMessage("""{"type":"pong","ts":1733180000500}""") as? DesktopControlMessage.Pong
        assertNotNull(pongMsg)
        assertEquals(1733180000500L, pongMsg!!.ts)
        assertEquals(42, computeControlRttMs(pongTs = pongMsg.ts, nowMs = 1733180000542L))
        assertEquals(0, computeControlRttMs(pongTs = pongMsg.ts, nowMs = 1733180000500L))
        assertNull(computeControlRttMs(pongTs = 0L, nowMs = 1733180000542L))
        assertNull(computeControlRttMs(pongTs = 1733180000600L, nowMs = 1733180000542L))
        assertNull(computeControlRttMs(pongTs = 1733180000000L, nowMs = 1733180090000L))
    }
    @Test fun unified9StateFsmEnforcesLadderLatchBackoffAndNoInfiniteSpinner() {
        assertEquals(5_000L, DesktopV2Protocol.WS_CONNECT_TIMEOUT_MS); assertEquals(4_000L, DesktopV2Protocol.FIRST_FRAME_WATCHDOG_MS); assertEquals(5_000L, DesktopV2Protocol.PING_INTERVAL_MS); assertEquals(15_000L, DesktopV2Protocol.PONG_TIMEOUT_MS); assertArrayEquals(longArrayOf(500L, 1_000L, 2_000L, 4_000L, 8_000L), DesktopV2Protocol.RECONNECT_BACKOFF_MS); assertEquals(10_000L, DesktopV2Protocol.STREAMING_RESET_BACKOFF_MS); assertEquals(10_000L, DesktopV2Protocol.FRAME_POLL_TIMEOUT_MS); assertEquals(2, DesktopV2Protocol.FRAME_POLL_MAX_CONSEC_ERRORS); assertEquals(400L, DesktopV2Protocol.computeReconnectDelayMs(0, jitterUnit = -1.0)); assertEquals(500L, DesktopV2Protocol.computeReconnectDelayMs(0, jitterUnit = 0.0)); assertEquals(600L, DesktopV2Protocol.computeReconnectDelayMs(0, jitterUnit = 1.0)); assertEquals(8_000L, DesktopV2Protocol.computeReconnectDelayMs(4, jitterUnit = 0.0)); assertEquals(9_600L, DesktopV2Protocol.computeReconnectDelayMs(99, jitterUnit = 1.0)); val ladder = DesktopV2Protocol.buildFallbackLadder(supportsV2 = true, supportsV2Hevc = true, supportsV1H264 = true, supportsV1Hevc = true, isLocalTarget = true, clientHwHevc = true); assertEquals(listOf(DesktopTransportTier.V2_HEVC, DesktopTransportTier.V2_H264, DesktopTransportTier.V2_JPEG, DesktopTransportTier.DEGRADED_POLLING), ladder); val fsm = DesktopSessionFsm(ladder, jitterProvider = { 0.0 })
        assertEquals(DesktopSessionState.Disconnected, fsm.currentState); var s = fsm.open(nowMs = 1_000L); assertEquals(DesktopSessionState.Connecting, s.state); assertEquals(DesktopTransportTier.V2_HEVC, s.tier); val hevcAttempt = s.attemptId; s = fsm.onWsOpen(hevcAttempt); assertEquals(DesktopSessionState.WaitingFirstFrame, s.state); s = fsm.onDecodeError(hevcAttempt, "hevc configure failed", nowMs = 1_500L); assertEquals(DesktopSessionState.Connecting, s.state); assertEquals(DesktopTransportTier.V2_H264, s.tier); val h264Attempt = s.attemptId; assertTrue(h264Attempt > hevcAttempt); s = fsm.onPreFirstFrameFailure(hevcAttempt, "stream_timeout", "stale close", nowMs = 1_600L); assertEquals(DesktopTransportTier.V2_H264, s.tier); assertEquals(h264Attempt, s.attemptId); s = fsm.onWsOpen(h264Attempt); assertEquals(DesktopSessionState.WaitingFirstFrame, s.state); s = fsm.onFirstFrameTimeout(h264Attempt, nowMs = 5_600L); assertEquals(DesktopSessionState.Connecting, s.state); assertEquals(DesktopTransportTier.V2_JPEG, s.tier); val jpegAttempt = s.attemptId; s = fsm.onConnectTimeout(jpegAttempt, nowMs = 10_600L); assertEquals(DesktopSessionState.DegradedPolling, s.state)
        assertEquals(DesktopTransportTier.DEGRADED_POLLING, s.tier); s = fsm.onPollingError("", "timeout 1"); assertEquals(DesktopSessionState.DegradedPolling, s.state); s = fsm.onPollingError("stream_timeout", "timeout 2"); assertEquals(DesktopSessionState.Error, s.state); assertEquals("stream_timeout", s.errorCode); s = fsm.manualRetry(nowMs = 20_000L); assertEquals(DesktopSessionState.Connecting, s.state); assertEquals(DesktopTransportTier.V2_HEVC, s.tier); val a1 = s.attemptId; s = fsm.onWsOpen(a1); s = fsm.onFrameRendered(a1, nowMs = 20_100L); assertEquals(DesktopSessionState.Streaming, s.state); assertTrue(s.hasRenderedFrame); s = fsm.onDecodeError(a1, "err1", nowMs = 21_000L); assertEquals(DesktopSessionState.Streaming, s.state); s = fsm.onDecodeError(a1, "err2", nowMs = 21_100L); assertEquals(DesktopSessionState.Streaming, s.state); s = fsm.onDecodeError(a1, "err3", nowMs = 21_200L)
        assertEquals(DesktopSessionState.Reconnecting, s.state); assertEquals(500L, s.reconnectDelayMs); val r1 = s.attemptId; s = fsm.onFrameRendered(r1, nowMs = 21_800L); assertEquals(DesktopSessionState.Streaming, s.state); s = fsm.onTickStreamingStable(nowMs = 31_800L); assertEquals(0, s.backoffIndex); assertEquals(0, s.totalReconnectAttempts); s = fsm.onStreamingDrop(r1, "", "closed", nowMs = 32_000L); assertEquals(DesktopSessionState.Reconnecting, s.state); assertEquals(500L, s.reconnectDelayMs); s = fsm.onPreFirstFrameFailure(s.attemptId, "", "fail1", nowMs = 32_600L); assertEquals(DesktopSessionState.Reconnecting, s.state); assertEquals(1_000L, s.reconnectDelayMs); s = fsm.onPreFirstFrameFailure(s.attemptId, "", "fail2", nowMs = 33_700L); assertEquals(DesktopSessionState.Reconnecting, s.state); assertEquals(2_000L, s.reconnectDelayMs); s = fsm.onPreFirstFrameFailure(s.attemptId, "", "fail3", nowMs = 35_800L)
        assertEquals(DesktopSessionState.Connecting, s.state); assertEquals(DesktopTransportTier.V2_H264, s.tier); s = fsm.pause(); assertEquals(DesktopSessionState.Paused, s.state); s = fsm.resume(nowMs = 36_000L); assertEquals(DesktopSessionState.Connecting, s.state); s = fsm.onPermissionDenied(s.attemptId, DesktopV2Protocol.ERR_SCREEN_RECORDING_DENIED, "denied"); assertEquals(DesktopSessionState.BlockedPermission, s.state); s = fsm.open(nowMs = 40_000L); s = fsm.onPreFirstFrameFailure(s.attemptId, DesktopV2Protocol.ERR_TARGET_OFFLINE, "offline", nowMs = 40_100L); assertEquals(DesktopSessionState.Error, s.state); assertEquals("target_offline", s.errorCode); s = fsm.switchToCompatMode(nowMs = 40_200L); assertEquals(DesktopSessionState.DegradedPolling, s.state); assertEquals(DesktopTransportTier.DEGRADED_POLLING, s.tier)
        for (unavailableCode in listOf(DesktopV2Protocol.ERR_SCREEN_LOCKED, DesktopV2Protocol.ERR_DISPLAY_ASLEEP)) {
            assertTrue("$unavailableCode must be terminal", DesktopV2Protocol.isTerminalSessionError(unavailableCode))
            s = fsm.open(nowMs = 50_000L)
            s = fsm.onPreFirstFrameFailure(s.attemptId, unavailableCode, unavailableCode, nowMs = 50_100L)
            assertEquals(DesktopSessionState.Error, s.state)
            assertEquals(unavailableCode, s.errorCode)
            s = fsm.switchToCompatMode(nowMs = 50_200L)
            s = fsm.onPollingError(unavailableCode, unavailableCode)
            assertEquals(DesktopSessionState.Error, s.state)
            assertEquals(unavailableCode, s.errorCode)
        }
        s = fsm.open(nowMs = 60_000L)
        s = fsm.onTargetState("locked")
        assertEquals(DesktopSessionState.Error, s.state)
        assertEquals(DesktopV2Protocol.ERR_SCREEN_LOCKED, s.errorCode)
        s = fsm.open(nowMs = 61_000L)
        s = fsm.onTargetState("asleep")
        assertEquals(DesktopSessionState.Error, s.state)
        assertEquals(DesktopV2Protocol.ERR_DISPLAY_ASLEEP, s.errorCode)
    }
    @Test fun targetResolutionServerInfoAndNetworkGuardsMatchSpec() {
        val info = HubJson.decodeFromString<ServerInfo>(
            """{"protocolVersion":2,"hostId":"mac-studio-1","capabilities":["desktop.v2","desktop.v2_hevc"]}""",
        )
        assertEquals("mac-studio-1", info.hostId); assertFalse(PebbleStore.supportsCapability("desktop.v2", serverInfo = null)); assertFalse(PebbleStore.supportsCapability("desktop.v2_hevc", serverInfo = null)); assertFalse(PebbleStore.supportsCapability("desktop.v2_remote_video", serverInfo = null)); assertTrue(PebbleStore.supportsCapability("desktop.ws_h264", serverInfo = null)); assertTrue(PebbleStore.supportsCapability("desktop.v2", serverInfo = info)); assertTrue(PebbleStore.supportsCapability("desktop.v2_hevc", serverInfo = info)); assertFalse(PebbleStore.supportsCapability("desktop.v2", serverInfo = info, unsupportedCaps = setOf("desktop.v2"))); assertTrue(PebbleStore.isLocalDesktopTarget("host:mac-studio-1", selfHostId = "mac-studio-1")); assertTrue(PebbleStore.isLocalDesktopTarget("host:mac-studio-1:virtual:bot1", selfHostId = "mac-studio-1")); assertFalse(PebbleStore.isLocalDesktopTarget("host:other-mac", selfHostId = "mac-studio-1")); assertTrue(DesktopV2Protocol.isNodeDesktopTarget("node:linux-box")); assertFalse(DesktopV2Protocol.isNodeDesktopTarget("host:other-mac")); val peerVideoLadder = DesktopV2Protocol.buildFallbackLadder(supportsV2 = true, supportsV2Hevc = true, supportsV1H264 = false, supportsV1Hevc = false, isLocalTarget = false, clientHwHevc = true, supportsV2RemoteVideo = true)
        assertEquals(listOf(DesktopTransportTier.V2_HEVC, DesktopTransportTier.V2_H264, DesktopTransportTier.V2_JPEG, DesktopTransportTier.DEGRADED_POLLING), peerVideoLadder); val nodeStillLadder = DesktopV2Protocol.buildFallbackLadder(supportsV2 = true, supportsV2Hevc = true, supportsV1H264 = false, supportsV1Hevc = false, isLocalTarget = false, clientHwHevc = true, supportsV2RemoteVideo = false); assertEquals(listOf(DesktopTransportTier.V2_JPEG, DesktopTransportTier.DEGRADED_POLLING), nodeStillLadder); assertTrue(PebbleStore.isLocalDesktopTarget("custom-target", selfHostId = "mac-studio-1", targets = listOf(DesktopTarget(id = "custom-target", local = true)))); assertFalse(PebbleStore.isLocalDesktopTarget("host:mac-studio-1", selfHostId = "mac-studio-1", targets = listOf(DesktopTarget(id = "host:mac-studio-1", local = false)))); assertEquals(10_000, SharedHttp.framePollClient.connectTimeoutMillis); assertEquals(10_000, SharedHttp.framePollClient.readTimeoutMillis); assertEquals(10_000, SharedHttp.framePollClient.writeTimeoutMillis); assertTrue(SharedHttp.framePollClient.interceptors.contains(CleartextHostPolicyInterceptor)); assertTrue(SharedHttp.framePollClient.networkInterceptors.contains(CleartextHostPolicyInterceptor))
        val pong = parseGridTextMessage("""{"type":"pong","ts":1733180000123}""") as? GridServerEvent.Pong
        assertNotNull(pong); assertEquals(1733180000123L, pong!!.ts); val meta = DesktopStreamMeta(imageWidth = 1920.0, imageHeight = 1080.0, logicalX = -1920.0, logicalY = 0.0, logicalWidth = 1920.0, logicalHeight = 1080.0); val pt = mapDesktopCanvasPointFull(500f, 500f, 1000f, 1000f, meta, clamp = false); assertNotNull(pt); assertEquals(0.5, pt!!.nx, 0.001); assertEquals(0.5, pt.ny, 0.001); assertEquals(-960.0, pt.x, 0.5); assertEquals(540.0, pt.y, 0.5)
    }
    @Test fun loadsSharedGoldenFixturesWhenPresent() {
        val dir = findTestdataDir() ?: return; val framingFile = File(dir, "framing_vectors.json")
        if (framingFile.isFile) {
            val root = HubJson.parseToJsonElement(framingFile.readText()).jsonObject; val validList = (root["valid"] ?: root["vectors"]) as? JsonArray
            validList?.forEach { elem -> val obj = elem.jsonObject; val hex = obj["hex"]?.asDisplayString() ?: return@forEach; val raw = hexToBytes(hex); val expectValid = obj["valid"]?.jsonPrimitive?.booleanOrNull ?: true; val hdr = DesktopV2Protocol.parseHeader(raw); if (expectValid) { assertNotNull("Expected valid framing vector: ${obj["name"]}", hdr); if (hdr!!.msgType == DesktopV2Protocol.MSG_TYPE_CODEC_CONFIG) { val cfg = DesktopV2Protocol.parseCodecConfig(raw, DesktopV2Protocol.HEADER_SIZE, hdr.payloadLen.toInt()); assertNotNull("Expected valid CodecConfig vector: ${obj["name"]}", cfg) } } else { assertNull("Expected invalid framing vector to be rejected: ${obj["name"]}", hdr) } }
            val invalidList = (root["invalid"] ?: root["negative"]) as? JsonArray
            invalidList?.forEach { elem -> val obj = elem.jsonObject; val hex = obj["hex"]?.asDisplayString() ?: return@forEach; val raw = hexToBytes(hex); val hdr = DesktopV2Protocol.parseHeader(raw); val validAll = if (hdr == null) { false } else if (hdr.msgType == DesktopV2Protocol.MSG_TYPE_CODEC_CONFIG) { DesktopV2Protocol.parseCodecConfig(raw, DesktopV2Protocol.HEADER_SIZE, hdr.payloadLen.toInt()) != null } else { true }; assertFalse("Expected invalid vector rejected: ${obj["name"]}", validAll) }
        }
        val controlFile = File(dir, "control_vectors.json")
        if (controlFile.isFile) {
            val root = HubJson.parseToJsonElement(controlFile.readText()).jsonObject; val errCodes = (root["errorCodes"] ?: root["error_codes"]) as? JsonArray
            errCodes?.forEach { elem ->
                val code = when (elem) {
                    is JsonObject -> elem["code"]?.asDisplayString().orEmpty()
                    else -> elem.asDisplayString().orEmpty()
                }
                if (code.isNotEmpty()) { assertNotNull("Missing i18n mapping for fixture error code: $code", DesktopV2Protocol.errorI18nKey(code)) }
            }
        }
    }
}
