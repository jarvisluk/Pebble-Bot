// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/MacMenuBarRuntime.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-apple-mesh.sh to update.

#if os(macOS)
import AppKit
import Observation
import ServiceManagement
import SwiftUI

public extension Notification.Name {
    static let pebbleMacWindowRevealing = Notification.Name("pebble.mac.windowRevealing")
}

/// Shared macOS launch-at-login and background window-suppression coordinator
/// used by both Pebble (bot-hub) and Pebble Remote Desktop.
@MainActor @Observable
public final class PebbleMacLaunchAtLoginManager {
    public static let shared = PebbleMacLaunchAtLoginManager()

    private let startWithoutWindowKey: String

    public var isEnabled: Bool = false
    public var requiresApproval: Bool = false
    public var startWithoutWindow: Bool
    public var lastError: String = ""
    public private(set) var isWindowlessSession: Bool = false

    @ObservationIgnored private var pendingWindowSuppression: Bool = false
    @ObservationIgnored private weak var attachedMainWindow: NSWindow?
    @ObservationIgnored private var windowlessObservers: [NSObjectProtocol] = []

    public init(startWithoutWindowKey: String = "pebble.mac.startWithoutWindow") {
        self.startWithoutWindowKey = startWithoutWindowKey
        if UserDefaults.standard.object(forKey: startWithoutWindowKey) == nil {
            self.startWithoutWindow = true
        } else {
            self.startWithoutWindow = UserDefaults.standard.bool(forKey: startWithoutWindowKey)
        }
        refreshStatus()
    }

    public static func detectLaunchedAsLoginItem() -> Bool {
        guard let event = NSAppleEventManager.shared().currentAppleEvent,
              event.eventID == AEEventID(kAEOpenApplication),
              let prop = event.paramDescriptor(forKeyword: AEKeyword(keyAEPropData)) else {
            return false
        }
        return prop.enumCodeValue == DescType(keyAELaunchedAsLogInItem)
    }

    public static func resolveShouldStartWithoutWindow(
        arguments: [String],
        environment: [String: String],
        launchedAsLoginItem: Bool,
        startWithoutWindowPref: Bool,
        isRegressionMode: Bool
    ) -> Bool {
        if isRegressionMode { return false }
        if arguments.contains("--background") || arguments.contains("--hidden") || environment["PEBBLE_START_HIDDEN"] == "1" {
            return true
        }
        return launchedAsLoginItem && startWithoutWindowPref
    }

    private func installWindowlessObservers() {
        guard windowlessObservers.isEmpty else { return }
        let names: [Notification.Name] = [
            NSWindow.didBecomeKeyNotification,
            NSWindow.didBecomeMainNotification,
            NSApplication.didBecomeActiveNotification
        ]
        for name in names {
            let token = NotificationCenter.default.addObserver(forName: name, object: nil, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated {
                    self?.enforceWindowlessState()
                }
            }
            windowlessObservers.append(token)
        }
    }

    private func removeWindowlessObservers() {
        for token in windowlessObservers {
            NotificationCenter.default.removeObserver(token)
        }
        windowlessObservers.removeAll()
    }

    private func enforceWindowlessState() {
        guard isWindowlessSession else { return }
        for w in NSApp.windows where w.level == .normal {
            w.alphaValue = 0
            w.orderOut(nil)
            w.close()
        }
        if NSApp.activationPolicy() != .accessory {
            NSApp.setActivationPolicy(.accessory)
        }
    }

    @discardableResult
    public func evaluateInitialLaunch(isRegressionMode: Bool = false) -> Bool {
        guard !isWindowlessSession else { return true }
        let shouldHide = Self.resolveShouldStartWithoutWindow(
            arguments: ProcessInfo.processInfo.arguments,
            environment: ProcessInfo.processInfo.environment,
            launchedAsLoginItem: Self.detectLaunchedAsLoginItem(),
            startWithoutWindowPref: startWithoutWindow,
            isRegressionMode: isRegressionMode
        )
        guard shouldHide else { return false }
        isWindowlessSession = true
        pendingWindowSuppression = true
        installWindowlessObservers()
        if NSApp.activationPolicy() != .accessory {
            NSApp.setActivationPolicy(.accessory)
        }
        for delay in [0.05, 0.25, 0.6, 1.2] {
            DispatchQueue.main.asyncAfter(deadline: .now() + delay) { [weak self] in
                self?.enforceWindowlessState()
            }
        }
        return true
    }

    public func attachMainWindow(_ window: NSWindow) {
        attachedMainWindow = window
        guard isWindowlessSession else {
            if window.alphaValue < 1 { window.alphaValue = 1 }
            return
        }
        pendingWindowSuppression = false
        window.alphaValue = 0
        window.orderOut(nil)
        DispatchQueue.main.async { [weak self] in
            self?.enforceWindowlessState()
        }
    }

    public func revealMainWindow(openWindow: (() -> Void)? = nil) {
        NotificationCenter.default.post(name: .pebbleMacWindowRevealing, object: nil)
        isWindowlessSession = false
        pendingWindowSuppression = false
        removeWindowlessObservers()
        if NSApp.activationPolicy() != .regular {
            NSApp.setActivationPolicy(.regular)
        }
        NSApp.activate(ignoringOtherApps: true)
        if let win = attachedMainWindow, win.isVisible || win.isMiniaturized {
            win.alphaValue = 1
            if win.isMiniaturized { win.deminiaturize(nil) }
            win.makeKeyAndOrderFront(nil)
        } else {
            openWindow?()
            DispatchQueue.main.async { [weak self] in
                if let win = self?.attachedMainWindow ?? NSApp.windows.first(where: { $0.level == .normal }) {
                    win.alphaValue = 1
                    win.makeKeyAndOrderFront(nil)
                }
            }
        }
    }

    public func refreshStatus() {
        let status = SMAppService.mainApp.status
        isEnabled = (status == .enabled)
        requiresApproval = (status == .requiresApproval)
    }

    public func setEnabled(_ enabled: Bool, ensureMenuBar: (() -> Void)? = nil) {
        lastError = ""
        do {
            if enabled {
                try SMAppService.mainApp.register()
            } else {
                try SMAppService.mainApp.unregister()
            }
        } catch {
            lastError = error.localizedDescription
        }
        refreshStatus()
        if (isEnabled || requiresApproval) && startWithoutWindow {
            ensureMenuBar?()
        }
    }

    public func setStartWithoutWindow(_ hidden: Bool, ensureMenuBar: (() -> Void)? = nil) {
        startWithoutWindow = hidden
        UserDefaults.standard.set(hidden, forKey: startWithoutWindowKey)
        if hidden {
            ensureMenuBar?()
        }
    }

    public func openSystemSettingsLoginItems() {
        SMAppService.openSystemSettingsLoginItems()
    }
}

private final class PebbleMacBackgroundLaunchObserverNSView: NSView {
    let manager: PebbleMacLaunchAtLoginManager

    init(manager: PebbleMacLaunchAtLoginManager) {
        self.manager = manager
        super.init(frame: .zero)
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        guard let window else { return }
        MainActor.assumeIsolated {
            manager.attachMainWindow(window)
        }
    }
}

public struct PebbleMacBackgroundLaunchWindowSuppressor: NSViewRepresentable {
    private let manager: PebbleMacLaunchAtLoginManager

    @MainActor
    public init(manager: PebbleMacLaunchAtLoginManager? = nil) {
        self.manager = manager ?? .shared
    }

    public func makeNSView(context: Context) -> NSView {
        PebbleMacBackgroundLaunchObserverNSView(manager: manager)
    }

    public func updateNSView(_ nsView: NSView, context: Context) {
        if let window = nsView.window {
            manager.attachMainWindow(window)
        }
    }
}
#endif
