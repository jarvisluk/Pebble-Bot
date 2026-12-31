import Foundation
import Observation
import SwiftUI
import XCTest
@testable import Pebble

#if os(macOS)
import AppKit

@Observable
private final class WindowFitToggleModel {
    var enabled: Bool = true
}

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

    func testRouterOpenStandaloneDesktopRoutesToDedicatedWindowWithoutMutatingMainDesktop() {
        let router = Router()
        router.inSettings = true
        var openedTargets: [String] = []
        router.onOpenStandaloneDesktopWindow = { target in
            openedTargets.append(target)
        }

        router.openStandaloneDesktop(target: "  MacMini-01  ")

        XCTAssertEqual(openedTargets, ["MacMini-01"])
        XCTAssertNil(router.desktop, "macOS standalone single-screen desktop must not replace the main chat window in place")
        XCTAssertTrue(router.inSettings, "opening a dedicated remote desktop window must not disturb main window settings state")
    }

    func testHubDesktopWindowFitDisabledNeverMutatesWindow() {
        struct ProbeView: View {
            var body: some View {
                Color.clear
                    .frame(minWidth: 760, maxWidth: .infinity, minHeight: 540, maxHeight: .infinity)
                    .hubDesktopWindowFit(enabled: false, hostKey: "test-disabled-\(UUID().uuidString)", videoWidth: 1920, videoHeight: 1080)
            }
        }

        let initialRect = NSRect(x: 120, y: 120, width: 1220, height: 780)
        let window = NSWindow(
            contentRect: initialRect,
            styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView],
            backing: .buffered,
            defer: false
        )
        window.minSize = NSSize(width: 760, height: 540)
        window.titleVisibility = .visible
        window.titlebarAppearsTransparent = true
        let toolbar = NSToolbar(identifier: "pebble.test.disabled.toolbar")
        toolbar.isVisible = true
        window.toolbar = toolbar
        let hosting = NSHostingController(rootView: ProbeView())
        hosting.sizingOptions = []
        window.contentViewController = hosting
        window.setFrame(initialRect, display: false)
        window.contentView?.layoutSubtreeIfNeeded()
        drainMainRunLoop(0.10)
        window.contentMinSize = NSSize(width: 760, height: 540)
        let initialFrame = window.frame
        let initialContentMin = window.contentMinSize

        window.contentView?.layoutSubtreeIfNeeded()
        drainMainRunLoop(0.15)

        XCTAssertEqual(window.contentAspectRatio, .zero)
        XCTAssertEqual(window.frame, initialFrame)
        XCTAssertTrue(
            window.contentMinSize == initialContentMin || window.contentMinSize == .zero,
            "contentMinSize must not remain locked to aspect-clamped minimum (got \(window.contentMinSize))"
        )
        XCTAssertEqual(window.titleVisibility, .visible)
        XCTAssertTrue(window.titlebarAppearsTransparent)
        XCTAssertTrue(window.styleMask.contains(.fullSizeContentView))
        XCTAssertEqual(window.toolbar?.isVisible, true)
    }

    func testHubDesktopWindowFitToggleToGridRestoresWindowConstraints() {
        struct ProbeView: View {
            let model: WindowFitToggleModel
            let hostKey: String
            var body: some View {
                Color.clear
                    .frame(minWidth: 320, maxWidth: .infinity, minHeight: 240, maxHeight: .infinity)
                    .hubDesktopWindowFit(enabled: model.enabled, hostKey: hostKey, videoWidth: 1920, videoHeight: 1080)
            }
        }

        let hostKey = "test-grid-toggle-\(UUID().uuidString)"
        let sizeStore = DesktopWindowSizeStore(keyPrefix: "pebble.desktop.windowSize")
        defer { sizeStore.clearSize(forHost: hostKey) }

        let model = WindowFitToggleModel()
        model.enabled = false
        let initialRect = NSRect(x: 120, y: 120, width: 1220, height: 780)
        let window = NSWindow(
            contentRect: initialRect,
            styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView],
            backing: .buffered,
            defer: false
        )
        window.titleVisibility = .visible
        window.titlebarAppearsTransparent = true
        let toolbar = NSToolbar(identifier: "pebble.test.toggle.toolbar")
        toolbar.isVisible = true
        window.toolbar = toolbar

        let hosting = NSHostingController(rootView: ProbeView(model: model, hostKey: hostKey))
        hosting.sizingOptions = []
        window.contentViewController = hosting
        window.setFrame(initialRect, display: false)
        window.contentView?.layoutSubtreeIfNeeded()
        drainMainRunLoop(0.10)
        window.contentMinSize = NSSize(width: 760, height: 540)
        let initialContentMin = window.contentMinSize

        // Enable window-fit (dedicated single-screen mode).
        model.enabled = true
        window.contentView?.layoutSubtreeIfNeeded()
        drainMainRunLoop(0.15)

        XCTAssertEqual(window.contentAspectRatio, NSSize(width: 1920, height: 1080))
        XCTAssertFalse(window.styleMask.contains(.fullSizeContentView))
        XCTAssertEqual(window.toolbar?.isVisible, false)

        // Switching to Grid mode disables window-fit and dismantles MacDesktopWindowFitView.
        model.enabled = false
        window.contentView?.layoutSubtreeIfNeeded()
        drainMainRunLoop(0.15)

        XCTAssertEqual(window.contentAspectRatio, .zero)
        XCTAssertEqual(window.resizeIncrements, NSSize(width: 1, height: 1))
        XCTAssertEqual(window.contentResizeIncrements, NSSize(width: 1, height: 1))
        XCTAssertTrue(
            window.contentMinSize == initialContentMin || window.contentMinSize == .zero,
            "contentMinSize must not remain locked to aspect-clamped minimum (got \(window.contentMinSize))"
        )
        XCTAssertEqual(window.titleVisibility, .visible)
        XCTAssertTrue(window.titlebarAppearsTransparent)
        XCTAssertTrue(window.styleMask.contains(.fullSizeContentView))
        XCTAssertEqual(window.toolbar?.isVisible, true)
    }
}
#endif
