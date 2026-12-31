import Foundation
import Observation
import SwiftUI
import XCTest
@testable import Pebble

#if os(macOS)
import AppKit

@MainActor
final class MacWindowFullscreenObservationXCTests: XCTestCase {
    private final class AtomicCounter: @unchecked Sendable {
        private let lock = NSLock()
        private var count = 0

        func increment() {
            lock.lock()
            count += 1
            lock.unlock()
        }

        var value: Int {
            lock.lock()
            defer { lock.unlock() }
            return count
        }
    }

    private func drainMainRunLoop(_ seconds: TimeInterval = 0.05) {
        RunLoop.main.run(until: Date().addingTimeInterval(seconds))
    }

    func testRepeatedBridgeUpdatesDoNotInvalidateObservation() {
        let controller = PlatformWindowFullscreenController()
        let window = NSWindow(
            contentRect: NSRect(x: 0, y: 0, width: 320, height: 240),
            styleMask: [.titled, .resizable],
            backing: .buffered,
            defer: false
        )
        let observerView = MacWindowFullscreenObserverView(frame: NSRect(x: 0, y: 0, width: 10, height: 10))
        window.contentView?.addSubview(observerView)
        observerView.controller = controller
        drainMainRunLoop()

        let bridge = MacWindowFullscreenBridge(controller: controller, onSystemChange: { _ in })
        let invalidations = AtomicCounter()
        withObservationTracking {
            _ = controller.currentWindowFullscreen
        } onChange: {
            invalidations.increment()
        }

        for _ in 0..<20 {
            bridge.applyUpdate(to: observerView)
            observerView.controller = controller
        }

        // Even binding a second observer view rewrites @ObservationIgnored closures without invalidating.
        let secondObserver = MacWindowFullscreenObserverView(frame: NSRect(x: 0, y: 0, width: 10, height: 10))
        window.contentView?.addSubview(secondObserver)
        secondObserver.controller = controller
        drainMainRunLoop()

        XCTAssertEqual(invalidations.value, 0, "Repeated MacWindowFullscreenBridge updates with the same controller must not invalidate currentWindowFullscreen observation")
    }

    func testSyncFromWindowTriggersObservationChangeWhenBound() {
        let controller = PlatformWindowFullscreenController()
        let window = NSWindow(
            contentRect: NSRect(x: 0, y: 0, width: 320, height: 240),
            styleMask: [.titled, .resizable],
            backing: .buffered,
            defer: false
        )
        let observerView = MacWindowFullscreenObserverView(frame: NSRect(x: 0, y: 0, width: 10, height: 10))
        window.contentView?.addSubview(observerView)
        // Bind so readWindowFullscreen closure is installed; currentWindowFullscreen must still track isSystemFullscreen.
        observerView.controller = controller
        drainMainRunLoop()

        let enterChanges = AtomicCounter()
        withObservationTracking {
            _ = controller.currentWindowFullscreen
        } onChange: {
            enterChanges.increment()
        }

        controller.syncFromWindow(true)
        XCTAssertTrue(controller.isSystemFullscreen)
        XCTAssertEqual(enterChanges.value, 1, "syncFromWindow(true) must fire onChange even when readWindowFullscreen closure is bound")

        let exitChanges = AtomicCounter()
        withObservationTracking {
            _ = controller.currentWindowFullscreen
        } onChange: {
            exitChanges.increment()
        }

        // Redundant sync with the same state must not spuriously fire onChange.
        controller.syncFromWindow(true)
        XCTAssertEqual(exitChanges.value, 0)

        controller.syncFromWindow(false)
        XCTAssertFalse(controller.isSystemFullscreen)
        XCTAssertEqual(exitChanges.value, 1, "syncFromWindow(false) must fire onChange when exiting system fullscreen")
    }

    func testHostedBridgeDoesNotEnterInfiniteRedrawLoop() {
        final class CounterBox {
            var bodyCount = 0
        }
        struct ProbeView: View {
            let controller: PlatformWindowFullscreenController
            let counter: CounterBox
            var body: some View {
                counter.bodyCount += 1
                let isFs = controller.currentWindowFullscreen
                return Color.clear
                    .frame(width: isFs ? 100 : 80, height: 40)
                    .hubBindWindowFullscreen(controller: controller) { _ in }
            }
        }

        let controller = PlatformWindowFullscreenController()
        let counter = CounterBox()
        let hosting = NSHostingView(rootView: ProbeView(controller: controller, counter: counter))
        hosting.frame = NSRect(x: 0, y: 0, width: 200, height: 100)

        let window = NSWindow(
            contentRect: NSRect(x: 0, y: 0, width: 200, height: 100),
            styleMask: [.titled, .resizable],
            backing: .buffered,
            defer: false
        )
        window.contentView = hosting
        hosting.layoutSubtreeIfNeeded()
        drainMainRunLoop(0.15)

        let settledCount = counter.bodyCount
        XCTAssertGreaterThan(settledCount, 0)
        XCTAssertLessThan(settledCount, 20, "SwiftUI view reading currentWindowFullscreen with hubBindWindowFullscreen must settle without redraw loop (got \(settledCount))")

        controller.syncFromWindow(true)
        hosting.layoutSubtreeIfNeeded()
        drainMainRunLoop(0.10)

        XCTAssertGreaterThan(counter.bodyCount, settledCount, "SwiftUI view must still re-evaluate when syncFromWindow updates fullscreen state")
    }
}
#endif
