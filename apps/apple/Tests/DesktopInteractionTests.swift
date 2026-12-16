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
}
