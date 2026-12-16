import XCTest
@testable import Pebble

final class DesktopInteractionTests: XCTestCase {
    func testDirectMoveDragStateMachine() {
        XCTAssertEqual(
            DesktopSingleFingerGesture.classifyDirectMove(isZoomed: false, readOnly: false, longPressDragActive: false),
            .mouseDrag
        )
        XCTAssertEqual(
            DesktopSingleFingerGesture.classifyDirectMove(isZoomed: true, readOnly: false, longPressDragActive: false),
            .viewportPan
        )
        XCTAssertEqual(
            DesktopSingleFingerGesture.classifyDirectMove(isZoomed: true, readOnly: false, longPressDragActive: true),
            .mouseDrag
        )
        XCTAssertEqual(
            DesktopSingleFingerGesture.classifyDirectMove(isZoomed: true, readOnly: false, longPressDragActive: false, armDrag: true),
            .mouseDrag
        )
        XCTAssertEqual(
            DesktopSingleFingerGesture.classifyDirectMove(isZoomed: false, readOnly: true, longPressDragActive: false, armDrag: true),
            .ignore
        )
        XCTAssertEqual(
            DesktopSingleFingerGesture.classifyDirectMove(isZoomed: true, readOnly: true, longPressDragActive: false, armDrag: false),
            .viewportPan
        )
    }

    func testMultiClickSupportsTripleClickAndResets() {
        var tracker = DesktopDoubleTapTracker()
        let pt = CGPoint(x: 120, y: 80)
        XCTAssertEqual(tracker.recordTap(at: pt, now: 1.00), 1)
        XCTAssertEqual(DesktopDoubleTapTracker.clickKind(for: 1), "click")
        XCTAssertEqual(tracker.recordTap(at: CGPoint(x: 125, y: 84), now: 1.18), 2)
        XCTAssertEqual(DesktopDoubleTapTracker.clickKind(for: 2), "double_click")
        XCTAssertEqual(tracker.recordTap(at: CGPoint(x: 122, y: 81), now: 1.36), 3)
        XCTAssertEqual(DesktopDoubleTapTracker.clickKind(for: 3), "click")
        XCTAssertEqual(tracker.recordTap(at: pt, now: 1.50), 1)
        XCTAssertEqual(tracker.recordTap(at: CGPoint(x: 200, y: 200), now: 1.60), 1)
        XCTAssertEqual(tracker.recordTap(at: CGPoint(x: 200, y: 200), now: 2.50), 1)
    }

    func testMacSideButtonMapping() {
        XCTAssertEqual(DesktopMacButtonMapper.buttonName(forButtonNumber: 0), "left")
        XCTAssertEqual(DesktopMacButtonMapper.buttonName(forButtonNumber: 1), "right")
        XCTAssertEqual(DesktopMacButtonMapper.buttonName(forButtonNumber: 2), "middle")
        XCTAssertEqual(DesktopMacButtonMapper.buttonName(forButtonNumber: 3), "back")
        XCTAssertEqual(DesktopMacButtonMapper.buttonName(forButtonNumber: 4), "forward")
    }

    func testMoveCoalescerFlushesFinalDragCoordinateBeforeMouseUp() {
        var coalescer = DesktopPointerMoveCoalescer<CGPoint>(minInterval: 0.016)
        XCTAssertEqual(coalescer.enqueue(CGPoint(x: 10, y: 10), now: 1.000), CGPoint(x: 10, y: 10))
        XCTAssertNil(coalescer.enqueue(CGPoint(x: 20, y: 10), now: 1.004))
        XCTAssertNil(coalescer.enqueue(CGPoint(x: 35, y: 15), now: 1.009))
        XCTAssertEqual(coalescer.flush(now: 1.010), CGPoint(x: 35, y: 15))
        XCTAssertNil(coalescer.flush(now: 1.012))
        coalescer.reset()
        XCTAssertEqual(coalescer.enqueue(CGPoint(x: 40, y: 20), now: 1.013), CGPoint(x: 40, y: 20))
    }

    func testTwoFinger2DScrollAndPinchClassification() {
        XCTAssertEqual(DesktopTwoFingerGesture.classify(distChange: 24, panTotal: 8), .pinch)
        XCTAssertEqual(DesktopTwoFingerGesture.classify(distChange: 4, panTotal: 16), .scroll)
        XCTAssertEqual(DesktopTwoFingerGesture.classify(distChange: 4, panTotal: 4), .pending)
        XCTAssertTrue(DesktopTwoFingerGesture.isRightClickTap(duration: 0.15))
        XCTAssertFalse(DesktopTwoFingerGesture.isRightClickTap(duration: 0.65))
        let delta = DesktopTwoFingerGesture.wheelDelta(panDx: -10, panDy: 15)
        XCTAssertEqual(delta.dx, 18.0, accuracy: 0.01)
        XCTAssertEqual(delta.dy, -27.0, accuracy: 0.01)
    }

    func testViewportActualSizeAndZoomRoundTrip() {
        let box = CGSize(width: 800, height: 600)
        let img = CGSize(width: 1920, height: 1080)
        let actual = DesktopViewportState.actualSizeScale(boxSize: box, imageSize: img)
        XCTAssertEqual(actual, 2.4, accuracy: 0.01)
        var vp = DesktopViewportState()
        vp = vp.settingScale(actual, boxSize: box, imageSize: img)
        XCTAssertTrue(vp.isZoomed)
        XCTAssertEqual(vp.scale, 2.4, accuracy: 0.01)
        let screenPt = CGPoint(x: 250, y: 180)
        let contentPt = vp.viewportToContent(screenPt, boxSize: box)
        let back = vp.contentToViewport(contentPt, boxSize: box)
        XCTAssertEqual(back.x, screenPt.x, accuracy: 0.01)
        XCTAssertEqual(back.y, screenPt.y, accuracy: 0.01)
        vp.reset()
        XCTAssertFalse(vp.isZoomed)
    }

    func testStickyModifiersResetOnBlurAndApplyToKeyEvent() {
        var mods = DesktopStickyModifiers(ctrl: true, alt: false, meta: true, shift: false)
        XCTAssertTrue(mods.hasAny)
        let applied = mods.applied(to: ["kind": "key", "key": "q", "code": "KeyQ"])
        XCTAssertEqual(applied["ctrl"] as? Bool, true)
        XCTAssertEqual(applied["meta"] as? Bool, true)
        XCTAssertNil(applied["alt"] as? Bool)
        mods.reset()
        XCTAssertFalse(mods.hasAny)
        let typed = DesktopStickyModifiers.shortcutKeyFromTypedDelta(oldText: "hi", newText: "hic")
        XCTAssertEqual(typed?.key, "c")
        XCTAssertEqual(typed?.code, "KeyC")
    }

    func testCursorShapeParsing() {
        XCTAssertEqual(DesktopCursorShape.parse("pointer"), .pointer)
        XCTAssertEqual(DesktopCursorShape.parse("pointingHand"), .pointer)
        XCTAssertEqual(DesktopCursorShape.parse("text"), .text)
        XCTAssertEqual(DesktopCursorShape.parse("i-beam"), .text)
        XCTAssertEqual(DesktopCursorShape.parse("grab"), .grab)
        XCTAssertEqual(DesktopCursorShape.parse("grabbing"), .grabbing)
        XCTAssertEqual(DesktopCursorShape.parse("ew-resize"), .ewResize)
        XCTAssertEqual(DesktopCursorShape.parse("ns-resize"), .nsResize)
        XCTAssertEqual(DesktopCursorShape.parse("crosshair"), .crosshair)
        XCTAssertEqual(DesktopCursorShape.parse("not-allowed"), .notAllowed)
        XCTAssertEqual(DesktopCursorShape.parse("none"), .none)
        XCTAssertEqual(DesktopCursorShape.parse("unknown-cursor"), .default)
        XCTAssertEqual(DesktopCursorShape.parse(nil), .default)
    }

    func testAudioPCMHeaderRoundTripAndRejection() throws {
        let pcm = Data([0x00, 0x01, 0xFF, 0x7F, 0x00, 0x80, 0x10, 0x20])
        let hdr = DesktopV2AudioHeader(ver: 2, codec: 1, channels: 1, reserved: 0, sampleRate: 24_000, ptsUs: 123_456_789)
        let encoded = hdr.encode(pcmPayload: pcm)
        XCTAssertEqual(encoded.count, 16 + pcm.count)
        let parsed = try DesktopV2AudioHeader.parse(encoded)
        XCTAssertEqual(parsed.header, hdr)
        XCTAssertEqual(parsed.pcmPayload, pcm)

        XCTAssertThrowsError(try DesktopV2AudioHeader.parse(Data(repeating: 0, count: 10))) { err in
            XCTAssertEqual(err as? DesktopV2AudioParseError, .truncatedHeader(actual: 10))
        }
        var badVer = encoded; badVer[0] = 1
        XCTAssertThrowsError(try DesktopV2AudioHeader.parse(badVer)) { err in
            XCTAssertEqual(err as? DesktopV2AudioParseError, .unsupportedVersion(1))
        }
        var badCodec = encoded; badCodec[1] = 9
        XCTAssertThrowsError(try DesktopV2AudioHeader.parse(badCodec)) { err in
            XCTAssertEqual(err as? DesktopV2AudioParseError, .unsupportedCodec(9))
        }
        var oddPCM = encoded; oddPCM.append(0xAA)
        XCTAssertThrowsError(try DesktopV2AudioHeader.parse(oddPCM)) { err in
            XCTAssertEqual(err as? DesktopV2AudioParseError, .misalignedPCMPayload(bytes: pcm.count + 1))
        }
    }

    func testKeyRemapModesAutoSwapAndRaw() {
        let cmdC: [String: Any] = ["kind": "key", "key": "c", "code": "KeyC", "meta": true]
        let autoOut = DesktopShortcutMapper.translate(cmdC, clientIsMac: true, remotePlatform: "linux", mode: .auto)
        XCTAssertEqual(autoOut["ctrl"] as? Bool, true)
        XCTAssertEqual(autoOut["meta"] as? Bool, false)

        let rawOut = DesktopShortcutMapper.translate(cmdC, clientIsMac: true, remotePlatform: "linux", mode: .raw)
        XCTAssertEqual(rawOut["meta"] as? Bool, true)
        XCTAssertNil(rawOut["ctrl"] as? Bool)

        let swapOut = DesktopShortcutMapper.translate(cmdC, clientIsMac: true, remotePlatform: "darwin", mode: .swapCmdCtrl)
        XCTAssertEqual(swapOut["ctrl"] as? Bool, true)
        XCTAssertEqual(swapOut["meta"] as? Bool, false)

        let standaloneMeta: [String: Any] = ["kind": "keydown", "key": "Meta", "code": "MetaLeft", "meta": true]
        let swappedMod = DesktopShortcutMapper.translate(standaloneMeta, clientIsMac: true, remotePlatform: "darwin", mode: .swapCmdCtrl)
        XCTAssertEqual(swappedMod["key"] as? String, "Control")
        XCTAssertEqual(swappedMod["code"] as? String, "ControlLeft")
        XCTAssertEqual(swappedMod["ctrl"] as? Bool, true)
        XCTAssertEqual(swappedMod["meta"] as? Bool, false)
    }

    func testGestureEventBuildersAndSwipeClassification() {
        let pinch = DesktopGestureEventBuilder.pinch(scale: 1.4, phase: "changed", nx: 0.25, ny: 0.75)
        XCTAssertEqual(pinch["kind"] as? String, "gesture")
        XCTAssertEqual(pinch["gesture"] as? String, "pinch")
        XCTAssertEqual(pinch["scale"] as? Double ?? 0, 1.4, accuracy: 0.001)
        XCTAssertEqual(pinch["phase"] as? String, "changed")

        let rot = DesktopGestureEventBuilder.rotate(rotation: 12.5, phase: "began", nx: 0.5, ny: 0.5)
        XCTAssertEqual(rot["kind"] as? String, "gesture")
        XCTAssertEqual(rot["gesture"] as? String, "rotate")
        XCTAssertEqual(rot["rotation"] as? Double ?? 0, 12.5, accuracy: 0.001)

        XCTAssertEqual(DesktopGestureEventBuilder.classifySwipe(dx: -60, dy: 10), "swipe_left")
        XCTAssertEqual(DesktopGestureEventBuilder.classifySwipe(dx: 60, dy: 5), "swipe_right")
        XCTAssertEqual(DesktopGestureEventBuilder.classifySwipe(dx: 8, dy: -70), "mission_control")
        XCTAssertEqual(DesktopGestureEventBuilder.classifySwipe(dx: 8, dy: 70), "app_expose")
        XCTAssertNil(DesktopGestureEventBuilder.classifySwipe(dx: 10, dy: 12))
    }

    func testStylusMetadataApplePencilAndMacTablet() {
        let pencil = DesktopStylusMetadata.fromApplePencil(force: 2.0, maxForce: 4.0, altitudeAngle: .pi / 4.0, azimuthAngle: 0.0)
        XCTAssertEqual(pencil.pointerType, "pen")
        XCTAssertEqual(pencil.pressure, 0.5, accuracy: 0.001)
        XCTAssertEqual(pencil.tiltX, 45.0, accuracy: 0.1)
        XCTAssertEqual(pencil.tiltY, 0.0, accuracy: 0.1)
        let applied = pencil.applying(to: ["kind": "move", "nx": 0.5, "ny": 0.5])
        XCTAssertEqual(applied["pointerType"] as? String, "pen")
        XCTAssertEqual(applied["pressure"] as? Double ?? 0, 0.5, accuracy: 0.001)

        let tablet = DesktopStylusMetadata.fromMacTablet(pressure: 0.8, tiltX: -0.5, tiltY: 0.25)
        XCTAssertEqual(tablet.pressure, 0.8, accuracy: 0.001)
        XCTAssertEqual(tablet.tiltX, -45.0, accuracy: 0.1)
        XCTAssertEqual(tablet.tiltY, 22.5, accuracy: 0.1)
    }

    @MainActor
    func testControlClientParsesDisplaysCursorClipboardImageAndOptions() {
        let client = DesktopControlClient()
        client.applyControlMessage([
            "type": "hello",
            "platform": "darwin",
            "activeDisplayId": "disp-2",
            "curtainEnabled": true,
            "lockOnDisconnect": true,
            "displays": [
                ["id": "disp-1", "name": "Built-in", "width": 1512, "height": 982, "primary": true],
                ["id": "disp-2", "name": "Studio Display", "width": 5120, "height": 2880, "primary": false]
            ]
        ])
        XCTAssertEqual(client.displays.count, 2)
        XCTAssertEqual(client.activeDisplayId, "disp-2")
        XCTAssertTrue(client.curtainEnabled)
        XCTAssertTrue(client.lockOnDisconnect)

        client.applyControlMessage(["type": "cursor_shape", "shape": "ew-resize"])
        XCTAssertEqual(client.remoteCursorShape, .ewResize)

        client.applyControlMessage([
            "type": "clipboard_data",
            "ok": true,
            "mime": "image/png",
            "imageBase64": "iVBORw0KGgo="
        ])
        XCTAssertEqual(client.lastClipboardMime, "image/png")
        XCTAssertEqual(client.lastClipboardImageBase64, "iVBORw0KGgo=")
        XCTAssertEqual(client.lastClipboardSeq, 1)
    }

    @MainActor
    func testControlClientV3CommandsViewOnlyAndRTT() {
        let client = DesktopControlClient()
        var sent: [[String: Any]] = []
        client.connected = true
        client.onSendControlJSONForTesting = { obj in sent.append(obj) }

        XCTAssertTrue(client.sendTypeText("hello world"))
        XCTAssertEqual(sent.count, 1)
        XCTAssertEqual(sent[0]["type"] as? String, "type_text")
        XCTAssertEqual(sent[0]["text"] as? String, "hello world")
        XCTAssertEqual(sent[0]["id"] as? Int, 1)

        XCTAssertTrue(client.sendReleaseAll())
        XCTAssertEqual(sent.count, 2)
        XCTAssertEqual(sent[1]["type"] as? String, "release_all")
        XCTAssertEqual(sent[1]["id"] as? Int, 2)

        XCTAssertTrue(client.sendRefreshStream())
        XCTAssertEqual(sent.count, 3)
        XCTAssertEqual(sent[2]["type"] as? String, "refresh_stream")
        XCTAssertEqual(sent[2]["id"] as? Int, 3)

        let recentTs = Int64(Date().timeIntervalSince1970 * 1000) - 25
        client.applyControlMessage(["type": "pong", "ts": recentTs])
        XCTAssertNotNil(client.rttMs)
        XCTAssertGreaterThanOrEqual(client.rttMs ?? -1, 0)
        XCTAssertLessThan(client.rttMs ?? 9999, 5000)

        client.viewOnly = true
        XCTAssertFalse(client.sendInput(["kind": "click", "nx": 0.5, "ny": 0.5]))
        XCTAssertFalse(client.sendTypeText("blocked"))
        XCTAssertFalse(client.sendClipboardSet("blocked"))
        XCTAssertEqual(sent.count, 3)
        XCTAssertTrue(client.sendReleaseAll())
        XCTAssertTrue(client.sendRefreshStream())
        XCTAssertEqual(sent.count, 5)
    }

    func testCrossOSSwapCmdCtrlAutoEnableAndModifierFlags() {
        XCTAssertTrue(DesktopShortcutMapper.shouldAutoSwapCmdCtrl(localPlatform: "darwin", remotePlatform: "windows"))
        XCTAssertTrue(DesktopShortcutMapper.shouldAutoSwapCmdCtrl(localPlatform: "darwin", remotePlatform: "linux"))
        XCTAssertFalse(DesktopShortcutMapper.shouldAutoSwapCmdCtrl(localPlatform: "darwin", remotePlatform: "darwin"))
        XCTAssertFalse(DesktopShortcutMapper.shouldAutoSwapCmdCtrl(localPlatform: "darwin", remotePlatform: ""))

        let cmdClick: [String: Any] = ["kind": "down", "button": "left", "nx": 0.4, "ny": 0.5, "meta": true]
        let swappedClick = DesktopShortcutMapper.translate(cmdClick, clientIsMac: true, remotePlatform: "linux", mode: .swapCmdCtrl)
        XCTAssertEqual(swappedClick["ctrl"] as? Bool, true)
        XCTAssertEqual(swappedClick["meta"] as? Bool, false)

        let ctrlWheel: [String: Any] = ["kind": "wheel", "dx": 0, "dy": -12, "ctrl": true]
        let swappedWheel = DesktopShortcutMapper.translate(ctrlWheel, clientIsMac: true, remotePlatform: "windows", mode: .swapCmdCtrl)
        XCTAssertEqual(swappedWheel["meta"] as? Bool, true)
        XCTAssertEqual(swappedWheel["ctrl"] as? Bool, false)
    }

    func testViewportEdgePanningAndTelemetryRtt() {
        let box = CGSize(width: 800, height: 600)
        let img = CGSize(width: 1920, height: 1080)
        var vp = DesktopViewportState()
        XCTAssertEqual(vp.applyingEdgePan(pointer: CGPoint(x: 5, y: 5), boxSize: box, imageSize: img), vp)

        vp = vp.settingScale(2.0, boxSize: box, imageSize: img)
        let pannedLeft = vp.applyingEdgePan(pointer: CGPoint(x: 4, y: 300), boxSize: box, imageSize: img)
        XCTAssertGreaterThan(pannedLeft.offset.width, vp.offset.width)

        let pannedRight = vp.applyingEdgePan(pointer: CGPoint(x: 796, y: 300), boxSize: box, imageSize: img)
        XCTAssertLessThan(pannedRight.offset.width, vp.offset.width)

        XCTAssertEqual(DesktopTelemetryFormat.rttText(18, live: true), "18 ms")
        XCTAssertEqual(DesktopTelemetryFormat.rttText(nil, live: true), "—")
        XCTAssertEqual(DesktopTelemetryFormat.rttText(18, live: false), "—")
    }
}
