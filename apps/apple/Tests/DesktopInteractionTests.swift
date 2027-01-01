import XCTest
import SwiftUI
@testable import Pebble

final class DesktopInteractionTests: XCTestCase {
    func testDirectMoveDragStateMachine() {
        XCTAssertEqual(
            DesktopSingleFingerGesture.classifyDirectMove(isZoomed: false, readOnly: false, longPressDragActive: false),
            .viewportPan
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
        XCTAssertEqual(
            DesktopSingleFingerGesture.classifyLongPressRelease(readOnly: false, didMove: false),
            .rightClick
        )
        XCTAssertEqual(
            DesktopSingleFingerGesture.classifyLongPressRelease(readOnly: false, didMove: true),
            .endDrag
        )
        XCTAssertEqual(
            DesktopSingleFingerGesture.classifyLongPressRelease(readOnly: true, didMove: false),
            .ignore
        )
    }

    func testFreePanAt1xAndKeyboardBottomInset() {
        let box = CGSize(width: 390, height: 844)
        let img = CGSize(width: 1920, height: 1080)
        var vp = DesktopViewportState()
        vp = vp.applyingPan(delta: CGSize(width: 500, height: -900), boxSize: box, imageSize: img, bottomInset: 280)
        XCTAssertTrue(vp.isPanned)
        XCTAssertTrue(vp.isTransformed)
        XCTAssertGreaterThan(vp.offset.width, 300)
        XCTAssertLessThan(vp.offset.height, -700)
        let pt = CGPoint(x: 195, y: 422)
        let content = vp.viewportToContent(pt, boxSize: box)
        let roundTrip = vp.contentToViewport(content, boxSize: box)
        XCTAssertEqual(roundTrip.x, pt.x, accuracy: 0.01)
        XCTAssertEqual(roundTrip.y, pt.y, accuracy: 0.01)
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

    func testWheelScrollEncodingAcceptsIntAndRoundedDoubleDeltas() {
        let intScroll = DesktopHIDPriorityDispatcher.serializeFastJSON([
            "type": "scroll", "nx": 0.5, "ny": 0.5, "dx": 18, "dy": -27
        ])
        XCTAssertEqual(intScroll, #"{"type":"scroll","nx":0.5,"ny":0.5,"dx":18,"dy":-27}"#)

        let doubleScroll = DesktopHIDPriorityDispatcher.serializeFastJSON([
            "type": "scroll", "nx": 0.5, "ny": 0.5, "dx": 18.4, "dy": -27.6, "scrollUnit": "pixel", "phase": "changed", "directionInverted": true
        ])
        XCTAssertEqual(doubleScroll, #"{"type":"scroll","nx":0.5,"ny":0.5,"dx":18.4,"dy":-27.6,"scrollUnit":"pixel","phase":"changed","directionInverted":true}"#)

        let spaceGesture = DesktopHIDPriorityDispatcher.serializeFastJSON([
            "type": "gesture", "gesture": "space_left"
        ])
        XCTAssertEqual(spaceGesture, #"{"type":"gesture","gesture":"space_left"}"#)

        let normalized = DesktopControlEventNormalizer.normalizeV2Event([
            "kind": "scroll", "nx": 0.5, "ny": 0.5, "dx": 18, "dy": -27
        ])
        XCTAssertEqual(normalized["kind"] as? String, "wheel")
        XCTAssertEqual(normalized["dx"] as? Int, 18)
        XCTAssertEqual(normalized["dy"] as? Int, -27)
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

    func testPortraitLetterbox6xZoomPanClampAndResetToExactFit() {
        let container = CGSize(width: 390, height: 844)
        let aspect: CGFloat = 16.0 / 9.0
        let fit = DesktopLetterboxCoordinateMapper.fittedVideoRect(in: container, aspect: aspect)

        let zoomed2x = DesktopAnchoredZoomHelper.zoomed(
            state: DesktopViewportState(),
            toScale: 2.0,
            anchor: CGPoint(x: 300, y: 422),
            containerSize: container,
            remoteAspect: aspect
        )
        let panned2x = DesktopAnchoredZoomHelper.panned(
            state: zoomed2x,
            by: CGSize(width: 9999, height: 9999),
            containerSize: container,
            remoteAspect: aspect
        )
        let minVisX = min(72.0, container.width * 0.22)
        let minVisY = min(72.0, container.height * 0.18)
        XCTAssertEqual(panned2x.offset.width, (fit.width * 2.0 + container.width) / 2.0 - minVisX, accuracy: 1e-3)
        XCTAssertEqual(panned2x.offset.height, (fit.height * 2.0 + container.height) / 2.0 - minVisY, accuracy: 1e-3)

        var zoomed6x = DesktopAnchoredZoomHelper.zoomed(
            state: zoomed2x,
            toScale: 6.0,
            anchor: CGPoint(x: 240, y: 410),
            containerSize: container,
            remoteAspect: aspect
        )
        XCTAssertEqual(zoomed6x.scale, 6.0, accuracy: 1e-4)
        for pt in [CGPoint(x: 0.15, y: 0.2), CGPoint(x: 0.5, y: 0.5), CGPoint(x: 0.85, y: 0.82)] {
            let screenPt = DesktopLetterboxCoordinateMapper.normalizedToViewport(
                normalizedPoint: pt,
                containerSize: container,
                remoteAspect: aspect,
                viewport: zoomed6x
            )
            let mapped = DesktopLetterboxCoordinateMapper.viewportToNormalized(
                point: screenPt,
                containerSize: container,
                remoteAspect: aspect,
                viewport: zoomed6x,
                clamp: false
            )
            XCTAssertNotNil(mapped)
            XCTAssertEqual(Double(mapped?.x ?? -1), Double(pt.x), accuracy: 1e-5)
            XCTAssertEqual(Double(mapped?.y ?? -1), Double(pt.y), accuracy: 1e-5)
        }

        zoomed6x.reset()
        XCTAssertEqual(zoomed6x.scale, 1.0, accuracy: 1e-6)
        XCTAssertEqual(zoomed6x.offset, .zero)
        XCTAssertFalse(zoomed6x.isZoomed)
        let topLeft = DesktopLetterboxCoordinateMapper.normalizedToViewport(
            normalizedPoint: .zero,
            containerSize: container,
            remoteAspect: aspect,
            viewport: zoomed6x
        )
        let bottomRight = DesktopLetterboxCoordinateMapper.normalizedToViewport(
            normalizedPoint: CGPoint(x: 1, y: 1),
            containerSize: container,
            remoteAspect: aspect,
            viewport: zoomed6x
        )
        XCTAssertEqual(topLeft.x, fit.minX, accuracy: 1e-4)
        XCTAssertEqual(topLeft.y, fit.minY, accuracy: 1e-4)
        XCTAssertEqual(bottomRight.x, fit.maxX, accuracy: 1e-4)
        XCTAssertEqual(bottomRight.y, fit.maxY, accuracy: 1e-4)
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
        XCTAssertEqual(DesktopStageCursorShape.parse("pointer"), .pointer)
        XCTAssertEqual(DesktopStageCursorShape.parse("pointingHand"), .pointer)
        XCTAssertEqual(DesktopStageCursorShape.parse("text"), .text)
        XCTAssertEqual(DesktopStageCursorShape.parse("i-beam"), .text)
        XCTAssertEqual(DesktopStageCursorShape.parse("grab"), .grab)
        XCTAssertEqual(DesktopStageCursorShape.parse("grabbing"), .grabbing)
        XCTAssertEqual(DesktopStageCursorShape.parse("ew-resize"), .ewResize)
        XCTAssertEqual(DesktopStageCursorShape.parse("ns-resize"), .nsResize)
        XCTAssertEqual(DesktopStageCursorShape.parse("crosshair"), .crosshair)
        XCTAssertEqual(DesktopStageCursorShape.parse("not-allowed"), .notAllowed)
        XCTAssertEqual(DesktopStageCursorShape.parse("none"), .none)
        XCTAssertEqual(DesktopStageCursorShape.parse("unknown-cursor"), .default)
        XCTAssertEqual(DesktopStageCursorShape.parse(nil), .default)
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
        #if os(macOS)
        XCTAssertEqual(DesktopGestureMode.platformDefault, .remoteGestures)
        #else
        XCTAssertEqual(DesktopGestureMode.platformDefault, .localZoom)
        #endif
        XCTAssertEqual(DesktopGestureEventBuilder.pinchFactor(fromMagnification: 0.25), 1.25, accuracy: 0.001)
        XCTAssertEqual(DesktopGestureEventBuilder.pinchFactor(fromMagnification: -2.0), 0.1, accuracy: 0.001)
        XCTAssertEqual(DesktopGestureEventBuilder.pinchFactor(fromMagnification: 20.0), 10.0, accuracy: 0.001)
        XCTAssertEqual(DesktopGestureEventBuilder.pinchFactor(fromMagnification: .nan), 1.0, accuracy: 0.001)
        XCTAssertEqual(DesktopGestureEventBuilder.phaseString(began: true, ended: false, cancelled: false), "began")
        XCTAssertEqual(DesktopGestureEventBuilder.phaseString(began: false, ended: false, cancelled: false), "changed")
        XCTAssertEqual(DesktopGestureEventBuilder.phaseString(began: false, ended: true, cancelled: false), "ended")
        XCTAssertEqual(DesktopGestureEventBuilder.phaseString(began: false, ended: true, cancelled: true), "cancelled")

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
        client.applyControlMessage(["type": "pong", "ts": recentTs, "clientTs": recentTs])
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

    func testPointerButtonBitmaskEncoding() {
        XCTAssertEqual(DesktopPointerButtonMask.bit(for: "left"), 1)
        XCTAssertEqual(DesktopPointerButtonMask.bit(for: "right"), 2)
        XCTAssertEqual(DesktopPointerButtonMask.bit(for: "middle"), 4)
        XCTAssertEqual(DesktopPointerButtonMask.bit(for: "back"), 8)
        XCTAssertEqual(DesktopPointerButtonMask.bit(for: "forward"), 16)
        XCTAssertEqual(DesktopPointerButtonMask.bit(for: "unknown"), 0)

        XCTAssertEqual(DesktopPointerButtonMask.bitmask(for: []), 0)
        XCTAssertEqual(DesktopPointerButtonMask.bitmask(for: ["left"]), 1)
        XCTAssertEqual(DesktopPointerButtonMask.bitmask(for: ["left", "right"]), 3)
        XCTAssertEqual(DesktopPointerButtonMask.bitmask(for: ["middle", "back", "forward"]), 28)
    }

    func testAdaptiveMoveCoalescerUsesFastDragCadenceAndPreservesButtonTransitions() {
        var coalescer = DesktopAdaptiveMoveCoalescer(hoverInterval: 0.016, dragInterval: 0.008)

        // Hover moves coalesce at 16ms.
        let h1 = coalescer.enqueue(["kind": "move", "nx": 0.1, "ny": 0.1, "buttons": 0, "buttonsSet": true], now: 1.000)
        XCTAssertNotNil(h1)
        XCTAssertNil(coalescer.enqueue(["kind": "move", "nx": 0.2, "ny": 0.1, "buttons": 0, "buttonsSet": true], now: 1.010))
        XCTAssertEqual(coalescer.flush(now: 1.016)?["nx"] as? Double, 0.2)

        // Button transition (0 -> 1) is never dropped or delayed even within the throttle window.
        let d1 = coalescer.enqueue(["kind": "move", "nx": 0.25, "ny": 0.2, "buttons": 1, "buttonsSet": true], now: 1.018)
        XCTAssertNotNil(d1)
        XCTAssertEqual(d1?["buttons"] as? Int, 1)

        // Drag moves coalesce at 8ms (120Hz), not 16ms.
        XCTAssertNil(coalescer.enqueue(["kind": "move", "nx": 0.30, "ny": 0.2, "buttons": 1, "buttonsSet": true], now: 1.022))
        XCTAssertLessThanOrEqual(coalescer.nextFlushDelay(now: 1.022), 0.005)
        let dFlushed = coalescer.flush(now: 1.026)
        XCTAssertEqual(dFlushed?["nx"] as? Double, 0.30)

        // Next drag move 8ms later passes immediately.
        let d2 = coalescer.enqueue(["kind": "move", "nx": 0.40, "ny": 0.2, "buttons": 1, "buttonsSet": true], now: 1.035)
        XCTAssertNotNil(d2)

        // Release transition (1 -> 0) passes immediately even 1ms later.
        let r1 = coalescer.enqueue(["kind": "move", "nx": 0.41, "ny": 0.2, "buttons": 0, "buttonsSet": true], now: 1.036)
        XCTAssertNotNil(r1)
        XCTAssertEqual(r1?["buttons"] as? Int, 0)
    }

    @MainActor
    func testControlClientAvoidsDoubleCoalescingAndPreservesButtonTransitions() {
        let client = DesktopControlClient()
        var sent: [[String: Any]] = []
        client.connected = true
        client.onSendControlJSONForTesting = { obj in sent.append(obj) }

        // Upstream-coalesced drag moves bypass second throttling and strip internal marker.
        XCTAssertTrue(client.sendInput([
            "kind": "move", "nx": 0.1, "ny": 0.1, "buttons": 1, "buttonsSet": true,
            DesktopControlClient.coalescedMarkerKey: true
        ]))
        XCTAssertTrue(client.sendInput([
            "kind": "move", "nx": 0.2, "ny": 0.2, "buttons": 1, "buttonsSet": true,
            DesktopControlClient.coalescedMarkerKey: true
        ]))
        XCTAssertEqual(sent.count, 2)
        let ev0 = sent[0]["event"] as? [String: Any]
        let ev1 = sent[1]["event"] as? [String: Any]
        XCTAssertNil(ev0?[DesktopControlClient.coalescedMarkerKey])
        XCTAssertEqual(ev0?["buttons"] as? Int, 1)
        XCTAssertEqual(ev0?["buttonsSet"] as? Bool, true)
        XCTAssertEqual(ev1?["nx"] as? Double, 0.2)

        // Direct uncoalesced caller: button transition (1 -> 0) must not be dropped.
        XCTAssertTrue(client.sendInput(["kind": "move", "nx": 0.25, "ny": 0.25, "buttons": 0, "buttonsSet": true]))
        XCTAssertEqual(sent.count, 3)
        let ev2 = sent[2]["event"] as? [String: Any]
        XCTAssertEqual(ev2?["buttons"] as? Int, 0)
    }

    @MainActor
    func testControlClientDropReconnectSendsReleaseAllAndResetsLocalInput() {
        let client = DesktopControlClient()
        var sent: [[String: Any]] = []
        client.connected = true
        client.onSendControlJSONForTesting = { obj in sent.append(obj) }

        let seqBefore = client.inputResetSeq
        XCTAssertTrue(client.sendInput(["kind": "down", "button": "left", "nx": 0.3, "ny": 0.3]))
        XCTAssertEqual(sent.count, 1)

        // Scenario A: WS drops mid-drag -> local inputResetSeq increments, connected becomes false.
        client.handleTransportDropped()
        XCTAssertFalse(client.connected)
        XCTAssertEqual(client.inputResetSeq, seqBefore + 1)

        // Reconnect + hello -> automatically sends release_all so remote buttons never stick.
        client.connected = true
        client.applyControlMessage(["type": "hello", "platform": "darwin", "targetState": "live"])
        XCTAssertEqual(sent.last?["type"] as? String, "release_all")
    }

    @MainActor
    func testControlClientSuppressesDragSpamOnOverloadControlHeldAndOffline() {
        let client = DesktopControlClient()
        var sent: [[String: Any]] = []
        client.connected = true
        client.onSendControlJSONForTesting = { obj in sent.append(obj) }

        // Scenario B1: control_held ack releases local drag state and suppresses subsequent moves.
        let seq0 = client.inputResetSeq
        client.applyControlMessage(["type": "input_ack", "id": 1, "ok": false, "code": "control_held", "error": "held"])
        XCTAssertEqual(client.inputResetSeq, seq0 + 1)
        XCTAssertFalse(client.sendInput(["kind": "move", "nx": 0.4, "ny": 0.4, "buttons": 1, "buttonsSet": true]))
        XCTAssertEqual(sent.count, 0)

        // Recovery via ok=true ack allows moves again.
        client.applyControlMessage(["type": "input_ack", "id": 2, "ok": true])
        XCTAssertTrue(client.sendInput(["kind": "move", "nx": 0.45, "ny": 0.45, "buttons": 0, "buttonsSet": true]))
        XCTAssertEqual(sent.count, 1)

        // Scenario B2: input_overloaded backs off moves without resetting active drag heldButtons.
        let seq1 = client.inputResetSeq
        client.applyControlMessage(["type": "input_ack", "id": 3, "ok": false, "code": "input_overloaded", "error": "busy"])
        XCTAssertEqual(client.inputResetSeq, seq1)
        XCTAssertFalse(client.sendInput(["kind": "move", "nx": 0.5, "ny": 0.5, "buttons": 1, "buttonsSet": true]))
        XCTAssertEqual(sent.count, 1)

        // Scenario B3: target_offline suppresses moves and resets local held state.
        client.applyControlMessage(["type": "input_ack", "id": 4, "ok": true])
        let seq2 = client.inputResetSeq
        client.applyControlMessage(["type": "target_state", "state": "offline", "code": "target_offline"])
        XCTAssertEqual(client.inputResetSeq, seq2 + 1)
        XCTAssertFalse(client.sendInput(["kind": "move", "nx": 0.6, "ny": 0.6, "buttons": 1, "buttonsSet": true]))
    }

    #if os(macOS)
    @MainActor
    func testMacCanvasPreventsWindowDragAndReleasesHeldButtonsBeforeBlur() {
        let view = SampleBufferCanvasNSView(frame: NSRect(x: 0, y: 0, width: 400, height: 300))
        XCTAssertFalse(view.mouseDownCanMoveWindow)

        var events: [[String: Any]] = []
        var blurOrder: [String] = []
        view.mapPoint = { pt, size, _ in
            DesktopMappedPoint(x: Double(pt.x), y: Double(pt.y), nx: Double(pt.x / size.width), ny: Double(pt.y / size.height))
        }
        view.onInput = { ev in
            events.append(ev)
            if let k = ev["kind"] as? String { blurOrder.append(k) }
        }
        view.onBlur = { blurOrder.append("blur") }

        let downEvent = NSEvent.mouseEvent(
            with: .leftMouseDown,
            location: NSPoint(x: 100, y: 50),
            modifierFlags: [],
            timestamp: 1.0,
            windowNumber: 0,
            context: nil,
            eventNumber: 1,
            clickCount: 1,
            pressure: 1.0
        )!
        let dragEvent = NSEvent.mouseEvent(
            with: .leftMouseDragged,
            location: NSPoint(x: 140, y: 80),
            modifierFlags: [],
            timestamp: 1.02,
            windowNumber: 0,
            context: nil,
            eventNumber: 2,
            clickCount: 1,
            pressure: 1.0
        )!
        view.mouseDown(with: downEvent)
        view.mouseDragged(with: dragEvent)

        XCTAssertEqual(view.currentHeldButtonsForTesting, ["left"])
        let moveEvent = events.last
        XCTAssertEqual(moveEvent?["kind"] as? String, "move")
        XCTAssertEqual(moveEvent?["buttons"] as? Int, DesktopPointerButtonMask.left)
        XCTAssertEqual(moveEvent?["buttonsSet"] as? Bool, true)

        // Scenario C: hiding the view mid-drag sends "up" for every held button BEFORE onBlur.
        blurOrder.removeAll()
        view.isHidden = true
        XCTAssertTrue(view.currentHeldButtonsForTesting.isEmpty)
        XCTAssertEqual(blurOrder, ["up", "blur"])

        // Local-only reset via inputResetSeq clears heldButtons without emitting remote up/blur.
        view.isHidden = false
        view.mouseDown(with: downEvent)
        XCTAssertEqual(view.currentHeldButtonsForTesting, ["left"])
        blurOrder.removeAll()
        view.inputResetSeq += 1
        XCTAssertTrue(view.currentHeldButtonsForTesting.isEmpty)
        XCTAssertTrue(blurOrder.isEmpty)
    }

    func testSampleBufferCanvasDoCommandForwardsSpecialKeysAndRespectsGuards() {
        let view = SampleBufferCanvasNSView(frame: NSRect(x: 0, y: 0, width: 400, height: 300))
        view.isInputActive = true
        view.isHidden = false
        var events: [[String: Any]] = []
        view.onInput = { events.append($0) }

        let cases: [(Selector, String, String, Bool)] = [
            (#selector(NSResponder.insertNewline(_:)), "Return", "Enter", false),
            (#selector(NSResponder.deleteBackward(_:)), "Backspace", "Backspace", false),
            (#selector(NSResponder.deleteForward(_:)), "Delete", "Delete", false),
            (#selector(NSResponder.insertTab(_:)), "Tab", "Tab", false),
            (#selector(NSResponder.insertBacktab(_:)), "Tab", "Tab", true),
            (#selector(NSResponder.cancelOperation(_:)), "Escape", "Escape", false),
            (#selector(NSResponder.moveLeft(_:)), "Left", "ArrowLeft", false),
            (#selector(NSResponder.moveRight(_:)), "Right", "ArrowRight", false),
            (#selector(NSResponder.moveUp(_:)), "Up", "ArrowUp", false),
            (#selector(NSResponder.moveDown(_:)), "Down", "ArrowDown", false),
            (#selector(NSResponder.moveToBeginningOfLine(_:)), "Home", "Home", false),
            (#selector(NSResponder.moveToEndOfLine(_:)), "End", "End", false),
            (#selector(NSResponder.pageUp(_:)), "PageUp", "PageUp", false),
            (#selector(NSResponder.pageDown(_:)), "PageDown", "PageDown", false),
        ]

        for (selector, expectedKey, expectedCode, expectedShift) in cases {
            events.removeAll()
            view.doCommand(by: selector)
            XCTAssertEqual(events.count, 1, "Expected 1 event for \(selector)")
            XCTAssertEqual(events.first?["kind"] as? String, "key")
            XCTAssertEqual(events.first?["key"] as? String, expectedKey)
            XCTAssertEqual(events.first?["code"] as? String, expectedCode)
            XCTAssertEqual(events.first?["shift"] as? Bool ?? false, expectedShift)
        }

        // Unknown selector does not emit.
        events.removeAll()
        view.doCommand(by: Selector(("unhandledCommand:")))
        XCTAssertTrue(events.isEmpty)

        // Inactive or hidden view ignores commands.
        view.isInputActive = false
        view.doCommand(by: #selector(NSResponder.insertNewline(_:)))
        XCTAssertTrue(events.isEmpty)

        view.isInputActive = true
        view.isHidden = true
        view.doCommand(by: #selector(NSResponder.deleteBackward(_:)))
        XCTAssertTrue(events.isEmpty)
    }

    @MainActor
    func testSampleBufferCanvasRepeatedPrintableKeyDownBypassesPressAndHoldSwallow() {
        let view = SampleBufferCanvasNSView(frame: NSRect(x: 0, y: 0, width: 400, height: 300))
        view.isInputActive = true
        view.isHidden = false
        var events: [[String: Any]] = []
        view.onInput = { events.append($0) }

        let repeatA = NSEvent.keyEvent(
            with: .keyDown,
            location: .zero,
            modifierFlags: [],
            timestamp: 1.5,
            windowNumber: 0,
            context: nil,
            characters: "a",
            charactersIgnoringModifiers: "a",
            isARepeat: true,
            keyCode: 0
        )!
        view.keyDown(with: repeatA)
        XCTAssertEqual(events.count, 1)
        XCTAssertEqual(events.first?["kind"] as? String, "text")
        XCTAssertEqual(events.first?["text"] as? String, "a")
    }

    @MainActor
    func testMacWindowFramePersistenceAndRouterBotRestoration() throws {
        let suiteName = "com.jarvislu.pebble.tests.macWindowFrame.\(UUID().uuidString)"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suiteName))
        defer { defaults.removePersistentDomain(forName: suiteName) }

        let store = MacWindowFrameStore(defaults: defaults)
        let target = NSRect(x: 140, y: 110, width: 1380, height: 860)
        store.saveMainFrame(target)

        // Fresh store instance simulates relaunch from UserDefaults.
        let reloaded = MacWindowFrameStore(defaults: defaults)
        XCTAssertEqual(reloaded.loadMainFrame(), target)

        // Real AppKit window + NSHostingController with sizingOptions = [] must retain target frame.
        let win = NSWindow(
            contentRect: target,
            styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView],
            backing: .buffered,
            defer: false
        )
        win.minSize = MacWindowFramePolicy.minMainSize
        let hosting = NSHostingController(
            rootView: Text("Pebble")
                .frame(minWidth: 760, maxWidth: .infinity, minHeight: 540, maxHeight: .infinity)
        )
        hosting.sizingOptions = []
        win.contentViewController = hosting
        win.setFrame(target, display: false)
        win.contentView?.layoutSubtreeIfNeeded()
        XCTAssertEqual(round(win.frame.width), 1380)
        XCTAssertEqual(round(win.frame.height), 860)
        win.contentViewController = nil

        // Router selected bot persistence & wide-layout restoration.
        let routerA = Router(persistSelectedBot: true, frameStore: store)
        routerA.openBot("bot-forge")
        XCTAssertEqual(reloaded.loadLastSelectedBotId(), "bot-forge")

        let bots = try JSONDecoder().decode(
            [BotStatus].self,
            from: Data(#"[{"id":"bot-main","name":"Pebble"},{"id":"bot-forge","name":"Forge"}]"#.utf8)
        )
        let routerB = Router(persistSelectedBot: true, frameStore: reloaded)
        XCTAssertFalse(routerB.restoreLastSelectedBotIfNeeded(bots: bots, compact: true))
        XCTAssertNil(routerB.selected)
        XCTAssertTrue(routerB.restoreLastSelectedBotIfNeeded(bots: bots, compact: false))
        XCTAssertEqual(routerB.selected, "bot-forge")
    }

    func testSplitColumnLayoutClampingAndInitialStageWidth() throws {
        let stage = HubSplitColumnLayout.stageChat
        let main = HubSplitColumnLayout.mainSidebar

        XCTAssertGreaterThanOrEqual(stage.minWidth, 340)
        XCTAssertGreaterThanOrEqual(stage.idealWidth, stage.minWidth)
        XCTAssertGreaterThanOrEqual(stage.detailMinWidth, 400)
        XCTAssertLessThanOrEqual(stage.minWidth + stage.detailMinWidth, MacWindowFramePolicy.minMainSize.width)

        XCTAssertGreaterThanOrEqual(main.minWidth, 260)
        XCTAssertGreaterThanOrEqual(main.idealWidth, main.minWidth)
        XCTAssertLessThanOrEqual(main.minWidth + main.detailMinWidth, MacWindowFramePolicy.minMainSize.width)

        // Fresh open (e.g. clicking a sub-agent card into Stage) starts at idealWidth, never ~200pt.
        XCTAssertEqual(stage.resolvedInitialWidth(saved: nil, containerWidth: 1220), 360)
        // Stale narrow persisted widths clamp safely to minWidth.
        XCTAssertEqual(stage.resolvedInitialWidth(saved: 197, containerWidth: 1220), 340)
        XCTAssertEqual(stage.resolvedInitialWidth(saved: 203.5, containerWidth: 1220), 340)
        XCTAssertEqual(main.resolvedInitialWidth(saved: 172, containerWidth: 1220), 264)

        // Non-drag resting layout correction restores any narrow AppKit layout pass.
        XCTAssertEqual(stage.needsRestCorrection(currentWidth: 197, containerWidth: 1220), 340)
        XCTAssertNil(stage.needsRestCorrection(currentWidth: 360, containerWidth: 1220))
        XCTAssertEqual(stage.needsRestCorrection(currentWidth: 520, containerWidth: 1220), 480)

        // Elastic drag release behavior.
        XCTAssertEqual(stage.resolveDragRelease(width: 230, velocity: 0, containerWidth: 1220), .collapse)
        XCTAssertEqual(stage.resolveDragRelease(width: 290, velocity: 0, containerWidth: 1220), .snapToMin(340))
        XCTAssertEqual(stage.resolveDragRelease(width: 410, velocity: 0, containerWidth: 1220), .settle(410))
        XCTAssertEqual(stage.resolveDragRelease(width: 520, velocity: 0, containerWidth: 1220), .snapToMax(480))

        // Persistence clamps corrupted/legacy narrow values in UserDefaults.
        let suiteName = "com.jarvislu.pebble.tests.splitColumn.\(UUID().uuidString)"
        let defaults = try XCTUnwrap(UserDefaults(suiteName: suiteName))
        defer { defaults.removePersistentDomain(forName: suiteName) }

        let store = SplitColumnWidthStore(defaults: defaults)
        defaults.set(200.0, forKey: stage.storageKey)
        XCTAssertEqual(store.loadWidth(for: stage, containerWidth: 1220), 340)

        store.saveWidth(408, for: stage, containerWidth: 1220)
        XCTAssertEqual(store.loadWidth(for: stage, containerWidth: 1220), 408)
        XCTAssertEqual(store.loadWidth(for: stage, containerWidth: 760), 360)
    }

    @MainActor
    func testStageNavigationSplitViewInitialWidthNotCrampedOnMac() throws {
        // Clear any saved stage width so we verify the fresh sub-agent card open path.
        SplitColumnWidthStore.shared.clearWidth(for: HubSplitColumnLayout.stageChat)
        defer { SplitColumnWidthStore.shared.clearWidth(for: HubSplitColumnLayout.stageChat) }

        struct TestStageSplitHost: View {
            @State private var visibility: NavigationSplitViewVisibility = .all
            @State private var motion = HubStageSidebarMotionState.liveForPlatform()
            var body: some View {
                NavigationSplitView(columnVisibility: $visibility) {
                    Color.clear
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                        .hubNativeElasticSplitColumn(
                            HubSplitColumnLayout.stageChat,
                            columnVisibility: $visibility,
                            motionState: motion,
                            velocitySign: 1
                        )
                } detail: {
                    Color.clear
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                        .navigationSplitViewColumnWidth(
                            min: HubSplitColumnLayout.stageChat.detailMinWidth,
                            ideal: 760
                        )
                }
                .navigationSplitViewStyle(.balanced)
            }
        }

        let win = NSWindow(
            contentRect: NSRect(x: 100, y: 100, width: 1220, height: 780),
            styleMask: [.titled, .closable, .miniaturizable, .resizable],
            backing: .buffered,
            defer: false
        )
        let hosting = NSHostingController(rootView: TestStageSplitHost())
        hosting.sizingOptions = []
        win.contentViewController = hosting
        win.setFrame(NSRect(x: 100, y: 100, width: 1220, height: 780), display: true)
        win.layoutIfNeeded()

        // Allow viewDidMoveToWindow + async split coordinator settlement passes to run.
        RunLoop.main.run(until: Date().addingTimeInterval(0.25))
        win.layoutIfNeeded()

        func findSplitView(in root: NSView) -> NSSplitView? {
            if let sv = root as? NSSplitView, sv.isVertical, sv.arrangedSubviews.count >= 2 {
                return sv
            }
            for child in root.subviews {
                if let hit = findSplitView(in: child) { return hit }
            }
            return nil
        }

        let contentView = try XCTUnwrap(win.contentView)
        let splitView = try XCTUnwrap(findSplitView(in: contentView), "Expected live NSSplitView inside NavigationSplitView")
        let sidebarWidth = splitView.arrangedSubviews[0].frame.width
        let detailWidth = splitView.arrangedSubviews[1].frame.width

        XCTAssertGreaterThanOrEqual(
            sidebarWidth,
            HubSplitColumnLayout.stageChat.minWidth - 1,
            "Stage left chat sidebar must never open cramped (~200pt); got \(sidebarWidth)pt"
        )
        XCTAssertEqual(
            sidebarWidth,
            HubSplitColumnLayout.stageChat.idealWidth,
            accuracy: 16,
            "Fresh Stage open should settle near idealWidth (360pt), got \(sidebarWidth)pt"
        )
        XCTAssertGreaterThanOrEqual(
            detailWidth,
            HubSplitColumnLayout.stageChat.detailMinWidth,
            "Right Stage detail pane must stay >= detailMinWidth; got \(detailWidth)pt"
        )

        if let svc = splitView.delegate as? NSSplitViewController, let firstItem = svc.splitViewItems.first {
            XCTAssertGreaterThanOrEqual(
                firstItem.minimumThickness,
                HubSplitColumnLayout.stageChat.minWidth - 0.5,
                "Resting sidebar minimumThickness must not leak drag hardMin (~197pt)"
            )
        }

        win.contentViewController = nil
    }
    #endif

    func testTouchHitTestExclusionCoversFullscreenTopPillAndYieldsCanvas() {
        // iPhone 15/16 Pro portrait with Dynamic Island (393x852, top safe inset 59pt).
        let portraitRects = DesktopTouchHitTestExclusion.excludedRects(
            canvasSize: CGSize(width: 393, height: 852),
            safeInsets: EdgeInsets(top: 59, leading: 0, bottom: 34, trailing: 0),
            isFullscreenStage: true,
            hasTopBanner: false,
            isZoomed: false,
            zoomBadgeOnLeadingEdge: true,
            showCompactPill: true,
            isReconnecting: false,
            showText: false
        )
        XCTAssertEqual(portraitRects.count, 1)
        // All 4 pill buttons sit centered at y = 59 + 8 .. 59 + 52 (center y = 89).
        for x in [105.0, 165.0, 225.0, 285.0] {
            XCTAssertTrue(
                DesktopTouchHitTestExclusion.shouldExclude(CGPoint(x: x, y: 89), excludedRects: portraitRects),
                "Top pill button at x=\(x) must be excluded from DesktopTouchControlUIView hit-testing"
            )
        }
        // Center of remote desktop canvas remains interactive.
        XCTAssertFalse(
            DesktopTouchHitTestExclusion.shouldExclude(CGPoint(x: 196, y: 426), excludedRects: portraitRects)
        )

        // iPhone landscape (852x393, top inset 0, leading/trailing 59).
        let landscapeRects = DesktopTouchHitTestExclusion.excludedRects(
            canvasSize: CGSize(width: 852, height: 393),
            safeInsets: EdgeInsets(top: 0, leading: 59, bottom: 21, trailing: 59),
            isFullscreenStage: true,
            hasTopBanner: false,
            isZoomed: true,
            zoomBadgeOnLeadingEdge: true,
            showCompactPill: true,
            isReconnecting: true,
            showText: false
        )
        // Pill + zoom-reset badge + reconnecting pill.
        XCTAssertEqual(landscapeRects.count, 3)
        XCTAssertTrue(DesktopTouchHitTestExclusion.shouldExclude(CGPoint(x: 426, y: 30), excludedRects: landscapeRects))
        XCTAssertTrue(DesktopTouchHitTestExclusion.shouldExclude(CGPoint(x: 90, y: 76), excludedRects: landscapeRects))
        XCTAssertTrue(DesktopTouchHitTestExclusion.shouldExclude(CGPoint(x: 426, y: 340), excludedRects: landscapeRects))
        XCTAssertFalse(DesktopTouchHitTestExclusion.shouldExclude(CGPoint(x: 426, y: 200), excludedRects: landscapeRects))

        // Non-fullscreen compact stage excludes bottom floating bar and interactive top-leading banner.
        let nonFullscreenRects = DesktopTouchHitTestExclusion.excludedRects(
            canvasSize: CGSize(width: 393, height: 700),
            safeInsets: EdgeInsets(top: 0, leading: 0, bottom: 34, trailing: 0),
            isFullscreenStage: false,
            hasTopBanner: false,
            isZoomed: false,
            zoomBadgeOnLeadingEdge: true,
            showCompactPill: false,
            isReconnecting: false,
            showText: false,
            hasInteractiveTopLeadingBanner: true,
            showBothTopLeadingBanners: false
        )
        XCTAssertEqual(nonFullscreenRects.count, 2)
        XCTAssertTrue(DesktopTouchHitTestExclusion.shouldExclude(CGPoint(x: 196, y: 630), excludedRects: nonFullscreenRects))
        XCTAssertTrue(DesktopTouchHitTestExclusion.shouldExclude(CGPoint(x: 100, y: 30), excludedRects: nonFullscreenRects))
        XCTAssertFalse(DesktopTouchHitTestExclusion.shouldExclude(CGPoint(x: 196, y: 350), excludedRects: nonFullscreenRects))
    }

    func testMacScrollHelperDiscreteLineVsPixelAndPhaseMapping() {
        // CGEvent discrete axis 1 (Y) & axis 2 (X): macOS +Y up / +X left -> Web +dy down / +dx right.
        let vertical = DesktopMacScrollHelper.normalizeDiscreteWheel(
            cgDeltaX: 0,
            cgDeltaY: -3,
            fallbackDeltaX: 0,
            fallbackDeltaY: -0.1
        )
        XCTAssertEqual(vertical?.dx, 0)
        XCTAssertEqual(vertical?.dy, 3)

        let horizontal = DesktopMacScrollHelper.normalizeDiscreteWheel(
            cgDeltaX: 2,
            cgDeltaY: 0,
            fallbackDeltaX: 0,
            fallbackDeltaY: 0
        )
        XCTAssertEqual(horizontal?.dx, -2)
        XCTAssertEqual(horizontal?.dy, 0)

        // Fallback fractional non-zero delta floors to magnitude 1.
        let fallback = DesktopMacScrollHelper.normalizeDiscreteWheel(
            cgDeltaX: nil,
            cgDeltaY: nil,
            fallbackDeltaX: 0.1,
            fallbackDeltaY: -0.2
        )
        XCTAssertEqual(fallback?.dx, -1)
        XCTAssertEqual(fallback?.dy, 1)

        // Pure horizontal discrete line scroll strips Shift; vertical preserves it.
        XCTAssertTrue(DesktopMacScrollHelper.shouldStripShift(scrollUnit: "line", dx: 3, dy: 0))
        XCTAssertFalse(DesktopMacScrollHelper.shouldStripShift(scrollUnit: "line", dx: 0, dy: 3))
        XCTAssertFalse(DesktopMacScrollHelper.shouldStripShift(scrollUnit: "pixel", dx: 3, dy: 0))

        XCTAssertEqual(DesktopMacScrollHelper.phaseString(mayBegin: true), "may_begin")
        XCTAssertEqual(DesktopMacScrollHelper.phaseString(began: true), "began")
        XCTAssertEqual(DesktopMacScrollHelper.phaseString(changed: true), "changed")
        XCTAssertEqual(DesktopMacScrollHelper.phaseString(ended: true), "ended")
        XCTAssertEqual(DesktopMacScrollHelper.phaseString(cancelled: true), "cancelled")
        XCTAssertNil(DesktopMacScrollHelper.phaseString())

        XCTAssertEqual(DesktopMacScrollHelper.momentumPhaseString(began: true), "began")
        XCTAssertEqual(DesktopMacScrollHelper.momentumPhaseString(changed: true), "changed")
        XCTAssertEqual(DesktopMacScrollHelper.momentumPhaseString(ended: true), "ended")
        XCTAssertEqual(DesktopMacScrollHelper.momentumPhaseString(cancelled: true), "ended")
        XCTAssertNil(DesktopMacScrollHelper.momentumPhaseString())
    }

    #if os(macOS)
    @MainActor
    func testMacSampleBufferCanvasScrollWheelLineAndTrackpadPhases() {
        let view = SampleBufferCanvasNSView(frame: NSRect(x: 0, y: 0, width: 800, height: 600))
        view.isInputActive = true
        var received: [[String: Any]] = []
        view.onInput = { payload in received.append(payload) }
        let pt = DesktopMappedPoint(x: 400, y: 300, nx: 0.5, ny: 0.5)

        // 1. Discrete vertical wheel emits scrollUnit="line" immediately.
        view.dispatchScrollWheel(
            targetPoint: pt,
            hasPreciseScrollingDeltas: false,
            scrollingDeltaX: 0,
            scrollingDeltaY: -3,
            cgDeltaX: 0,
            cgDeltaY: -3,
            modifierFlags: [.control]
        )
        XCTAssertEqual(received.count, 1)
        XCTAssertEqual(received[0]["kind"] as? String, "wheel")
        XCTAssertEqual(received[0]["dx"] as? Int, 0)
        XCTAssertEqual(received[0]["dy"] as? Int, 3)
        XCTAssertEqual(received[0]["scrollUnit"] as? String, "line")
        XCTAssertEqual(received[0]["ctrl"] as? Bool, true)
        XCTAssertNil(received[0]["phase"])

        // 2. Discrete horizontal wheel with Shift strips shift so remote macOS does not transpose twice.
        view.dispatchScrollWheel(
            targetPoint: pt,
            hasPreciseScrollingDeltas: false,
            scrollingDeltaX: 1,
            scrollingDeltaY: 0,
            cgDeltaX: 1,
            cgDeltaY: 0,
            modifierFlags: [.shift]
        )
        XCTAssertEqual(received.count, 2)
        XCTAssertEqual(received[1]["dx"] as? Int, -1)
        XCTAssertEqual(received[1]["dy"] as? Int, 0)
        XCTAssertEqual(received[1]["scrollUnit"] as? String, "line")
        XCTAssertNil(received[1]["shift"])

        // 3. Synthetic momentum on discrete wheel is dropped.
        view.dispatchScrollWheel(
            targetPoint: pt,
            hasPreciseScrollingDeltas: false,
            scrollingDeltaX: 0,
            scrollingDeltaY: -1,
            cgDeltaX: 0,
            cgDeltaY: -1,
            momentumPhase: .changed
        )
        XCTAssertEqual(received.count, 2)

        // 4. Continuous trackpad pixel scroll forwards exact sub-pixel Double deltas, full lifecycle
        // phases (may_begin / began / changed / ended / momentum), and directionInverted.
        view.dispatchScrollWheel(
            targetPoint: pt,
            hasPreciseScrollingDeltas: true,
            scrollingDeltaX: 0.0,
            scrollingDeltaY: 0.0,
            phase: .mayBegin,
            momentumPhase: [],
            isDirectionInvertedFromDevice: true
        )
        XCTAssertEqual(received.count, 3)
        XCTAssertEqual(received[2]["dx"] as? Double, 0.0)
        XCTAssertEqual(received[2]["dy"] as? Double, 0.0)
        XCTAssertEqual(received[2]["scrollUnit"] as? String, "pixel")
        XCTAssertEqual(received[2]["phase"] as? String, "may_begin")
        XCTAssertEqual(received[2]["directionInverted"] as? Bool, true)

        view.dispatchScrollWheel(
            targetPoint: pt,
            hasPreciseScrollingDeltas: true,
            scrollingDeltaX: -4.25,
            scrollingDeltaY: 12.75,
            phase: .changed,
            momentumPhase: [],
            isDirectionInvertedFromDevice: true
        )
        XCTAssertEqual(received.count, 4)
        XCTAssertEqual(received[3]["dx"] as? Double ?? 0, 4.25, accuracy: 0.0001)
        XCTAssertEqual(received[3]["dy"] as? Double ?? 0, -12.75, accuracy: 0.0001)
        XCTAssertEqual(received[3]["scrollUnit"] as? String, "pixel")
        XCTAssertEqual(received[3]["phase"] as? String, "changed")
        XCTAssertEqual(received[3]["directionInverted"] as? Bool, true)
        XCTAssertNil(received[3]["momentumPhase"])

        view.dispatchScrollWheel(
            targetPoint: pt,
            hasPreciseScrollingDeltas: true,
            scrollingDeltaX: 0.0,
            scrollingDeltaY: 0.0,
            phase: .ended,
            momentumPhase: [],
            isDirectionInvertedFromDevice: true
        )
        XCTAssertEqual(received.count, 5)
        XCTAssertEqual(received[4]["dx"] as? Double, 0.0)
        XCTAssertEqual(received[4]["dy"] as? Double, 0.0)
        XCTAssertEqual(received[4]["scrollUnit"] as? String, "pixel")
        XCTAssertEqual(received[4]["phase"] as? String, "ended")

        // 5. Releasing held inputs during an active trackpad scroll emits a clean cancelled boundary.
        view.dispatchScrollWheel(
            targetPoint: pt,
            hasPreciseScrollingDeltas: true,
            scrollingDeltaX: -0.5,
            scrollingDeltaY: 0.0,
            phase: .began,
            momentumPhase: [],
            isDirectionInvertedFromDevice: false
        )
        XCTAssertEqual(received.count, 6)
        view.releaseHeldInputs(notifyBlur: false)
        XCTAssertEqual(received.count, 7)
        XCTAssertEqual(received[6]["kind"] as? String, "wheel")
        XCTAssertEqual(received[6]["phase"] as? String, "cancelled")

        // 6. Non-conflicting macOS remote Space / Mission Control keyboard shortcuts (⌃⌥⌘←/→/↑).
        XCTAssertEqual(
            SampleBufferCanvasNSView.remoteSystemAction(forKeyCode: 123, modifierFlags: [.control, .option, .command]),
            .spaceLeft
        )
        XCTAssertEqual(
            SampleBufferCanvasNSView.remoteSystemAction(forKeyCode: 124, modifierFlags: [.control, .option, .command]),
            .spaceRight
        )
        XCTAssertEqual(
            SampleBufferCanvasNSView.remoteSystemAction(forKeyCode: 126, modifierFlags: [.control, .option, .command]),
            .missionControl
        )
        // Local macOS Ctrl+Arrow must never be hijacked.
        XCTAssertNil(SampleBufferCanvasNSView.remoteSystemAction(forKeyCode: 123, modifierFlags: [.control]))
        XCTAssertNil(SampleBufferCanvasNSView.remoteSystemAction(forKeyCode: 126, modifierFlags: [.control]))

        let spacePayload = DesktopGestureEventBuilder.spaceLeft()
        XCTAssertEqual(spacePayload["kind"] as? String, "gesture")
        XCTAssertEqual(spacePayload["gesture"] as? String, "space_left")
    }
    #endif
}
