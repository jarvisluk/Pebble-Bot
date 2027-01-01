// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/PebblePermissionDragGuidePanel.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-apple-mesh.sh to update.

import SwiftUI

public struct PebblePermissionDragGuideStatus: Equatable, Sendable {
    public var isGranted: Bool
    public var needsRestart: Bool
    public var displayName: String?

    public init(isGranted: Bool, needsRestart: Bool = false, displayName: String? = nil) {
        self.isGranted = isGranted
        self.needsRestart = needsRestart
        self.displayName = displayName
    }
}

public struct PebblePermissionDragGuideStrings: Sendable {
    public var titleFormat: String
    public var badge: String
    public var hint: String
    public var granted: String
    public var needsRestart: String
    public var relaunchButton: String
    public var resetButton: String
    public var revealButton: String
    public var closeLabel: String
    public var permissionName: @Sendable (String) -> String

    public init(
        titleFormat: String,
        badge: String,
        hint: String,
        granted: String,
        needsRestart: String,
        relaunchButton: String,
        resetButton: String,
        revealButton: String,
        closeLabel: String,
        permissionName: @escaping @Sendable (String) -> String
    ) {
        self.titleFormat = titleFormat
        self.badge = badge
        self.hint = hint
        self.granted = granted
        self.needsRestart = needsRestart
        self.relaunchButton = relaunchButton
        self.resetButton = resetButton
        self.revealButton = revealButton
        self.closeLabel = closeLabel
        self.permissionName = permissionName
    }

    /// Canonical i18n keys matching the shared Pebble ecosystem catalog.
    public enum I18nKeys {
        public static let titleFormat = "permDragGuideTitle"
        public static let badge = "permDragGuideBadge"
        public static let hint = "permDragGuideHint"
        public static let granted = "permDragGuideGranted"
        public static let needsRestart = "permDragGuideNeedsRestart"
        public static let relaunchButton = "permDragGuideRelaunchBtn"
        public static let resetButton = "permDragGuideResetBtn"
        public static let revealButton = "permDragGuideRevealBtn"
        public static let closeLabel = "close"
        public static let permissionNamePrefix = "deskPermName_"

        public static func permissionNameKey(for id: String) -> String {
            "\(permissionNamePrefix)\(id)"
        }
    }

    /// Default English fallback display name for a macOS permission identifier.
    public static func defaultPermissionName(for id: String) -> String {
        switch id {
        case "screen_recording": return "Screen Recording"
        case "accessibility":
            #if os(macOS) // nativecheck:allow
            if ProcessInfo.processInfo.operatingSystemVersion.majorVersion >= 27 {
                return "Device Control and Data Access"
            }
            #endif
            return "Accessibility"
        case "input_monitoring": return "Input Monitoring"
        case "automation": return "Automation (System Events)"
        case "full_disk_access": return "Full Disk Access"
        default: return id
        }
    }

    public static func `default`(appName: String = "Pebble") -> PebblePermissionDragGuideStrings {
        PebblePermissionDragGuideStrings(
            titleFormat: "Drag to Grant · {name}",
            badge: "Drag icon into System Settings",
            hint: "Drag the \(appName) icon on the left directly into the System Settings list to register this build.",
            granted: "Permission granted! Closing guide…",
            needsRestart: "Permission granted. Reload or relaunch \(appName) to apply.",
            relaunchButton: "Apply & Relaunch",
            resetButton: "Stuck? Reset Entry",
            revealButton: "Reveal in Finder",
            closeLabel: "Close",
            permissionName: { id in
                Self.defaultPermissionName(for: id)
            }
        )
    }

    /// Builds localized drag-guide strings from a `(key, defaultValue)` lookup closure.
    /// Supports `{appName}` placeholders in `hint` and `needsRestart`.
    public static func localized(
        appName: String = "Pebble",
        _ localize: @escaping @Sendable (String, String) -> String
    ) -> PebblePermissionDragGuideStrings {
        let fallback = Self.default(appName: appName)
        let resolveAppTemplate: (String, String) -> String = { key, defaultValue in
            localize(key, defaultValue)
                .replacingOccurrences(of: "{appName}", with: appName)
        }
        return PebblePermissionDragGuideStrings(
            titleFormat: localize(I18nKeys.titleFormat, fallback.titleFormat),
            badge: localize(I18nKeys.badge, fallback.badge),
            hint: resolveAppTemplate(I18nKeys.hint, fallback.hint),
            granted: localize(I18nKeys.granted, fallback.granted),
            needsRestart: resolveAppTemplate(I18nKeys.needsRestart, fallback.needsRestart),
            relaunchButton: localize(I18nKeys.relaunchButton, fallback.relaunchButton),
            resetButton: localize(I18nKeys.resetButton, fallback.resetButton),
            revealButton: localize(I18nKeys.revealButton, fallback.revealButton),
            closeLabel: localize(I18nKeys.closeLabel, fallback.closeLabel),
            permissionName: { id in
                localize(I18nKeys.permissionNameKey(for: id), Self.defaultPermissionName(for: id))
            }
        )
    }

    public func replacingAppName(from oldName: String, to newName: String) -> PebblePermissionDragGuideStrings {
        guard !newName.isEmpty else { return self }
        var copy = self
        copy.hint = copy.hint.replacingOccurrences(of: "{appName}", with: newName)
        copy.needsRestart = copy.needsRestart.replacingOccurrences(of: "{appName}", with: newName)
        if !oldName.isEmpty, oldName != newName {
            copy.hint = copy.hint.replacingOccurrences(of: oldName, with: newName)
            copy.needsRestart = copy.needsRestart.replacingOccurrences(of: oldName, with: newName)
        }
        return copy
    }
}

public enum PebblePermissionDragGuideBundleInfo {
    public static func displayName(for bundleURL: URL) -> String? {
        if let bundle = Bundle(url: bundleURL) {
            let name = (bundle.object(forInfoDictionaryKey: "CFBundleDisplayName") as? String)
                ?? (bundle.object(forInfoDictionaryKey: "CFBundleName") as? String)
            if let trimmed = name?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty {
                return trimmed
            }
        }
        let fileName = bundleURL.deletingPathExtension().lastPathComponent.trimmingCharacters(in: .whitespacesAndNewlines)
        return fileName.isEmpty ? nil : fileName
    }
}

#if os(macOS) // nativecheck:allow
import AppKit
import CoreGraphics

private final class PebbleFloatingGuidePanel: NSPanel {
    override var canBecomeKey: Bool { false }
    override var canBecomeMain: Bool { false }
}

@MainActor @Observable
final class PebblePermissionDragGuideState {
    enum DockSide {
        case rightOfSettings
        case leftOfSettings
        case floating
    }
    var permissionId: String = ""
    var dockSide: DockSide = .floating
    var isGranted: Bool = false
    var needsRestart: Bool = false
    var displayName: String = ""
    var strings: PebblePermissionDragGuideStrings = .default()
    var targetBundleURL: URL = Bundle.main.bundleURL
}

/// Floating non-activating NSPanel that docks beside macOS System Settings
/// and lets users drag the running app bundle directly into Privacy & Security lists.
@MainActor
public final class PebblePermissionDragGuidePanel {
    public static let shared = PebblePermissionDragGuidePanel()
    public static let supportedPermissionIds: Set<String> = ["screen_recording", "accessibility", "full_disk_access"]

    private static let panelWidth: CGFloat = 336
    private static let minPanelHeight: CGFloat = 180
    private static let maxPanelHeight: CGFloat = 420
    private static let systemSettingsBundleId = "com.apple.systempreferences"
    private static let companionFocusBundleIds: Set<String> = [
        "com.apple.systempreferences",
        "com.apple.UserNotificationCenter",
        "com.apple.SecurityAgent",
        "com.apple.CoreServicesUIAgent"
    ]

    private let state = PebblePermissionDragGuideState()
    private var panel: PebbleFloatingGuidePanel?
    private var hostingController: NSHostingController<PebblePermissionDragGuideContentView>?
    private var moveObserver: NSObjectProtocol?
    private var workspaceActivateObserver: NSObjectProtocol?
    private var workspaceTerminateObserver: NSObjectProtocol?
    private var followTimer: Timer?
    private var autoCloseTask: Task<Void, Never>?
    private var pendingResizeTask: Task<Void, Never>?
    private var positionTask: Task<Void, Never>?
    private var statusProvider: (@MainActor (String) -> PebblePermissionDragGuideStatus?)?
    private var onResetHandler: (() -> Void)?
    private var onApplyRestartHandler: (() -> Void)?
    private var shownAt: Date = .distantPast
    private var isSessionActive = false
    private var sawSystemSettings = false
    private var userMovedPanel = false
    private var isProgrammaticMove = false
    private var isUpdatingFrame = false
    private var lastAnchorFrame: NSRect = .zero
    private var cachedHeights: [String: CGFloat] = [:]
    private var stationaryTicks = 0
    private var currentPollInterval: TimeInterval = 0.5
    public private(set) var activePermissionId: String = ""

    private init() {}

    public static func supports(_ permissionId: String) -> Bool {
        supportedPermissionIds.contains(permissionId)
    }

    public static func revealRunningAppInFinder() {
        revealAppInFinder(bundleURL: nil)
    }

    public static func revealAppInFinder(bundleURL: URL? = nil) {
        NSWorkspace.shared.activateFileViewerSelecting([bundleURL ?? Bundle.main.bundleURL])
    }

    public static func bundleDisplayName(for bundleURL: URL) -> String? {
        PebblePermissionDragGuideBundleInfo.displayName(for: bundleURL)
    }

    public func show(
        for permissionId: String,
        strings: PebblePermissionDragGuideStrings = .default(),
        targetBundleURL: URL? = nil,
        statusProvider: (@MainActor (String) -> PebblePermissionDragGuideStatus?)? = nil,
        onReset: (() -> Void)? = nil,
        onApplyRestart: (() -> Void)? = nil
    ) {
        guard Self.supports(permissionId) else { return }
        activePermissionId = permissionId
        state.permissionId = permissionId
        state.strings = strings
        state.targetBundleURL = targetBundleURL ?? Bundle.main.bundleURL
        self.statusProvider = statusProvider
        self.onResetHandler = onReset
        self.onApplyRestartHandler = onApplyRestart
        syncStatusFromProvider()

        isSessionActive = true
        shownAt = Date()
        sawSystemSettings = !NSRunningApplication.runningApplications(withBundleIdentifier: Self.systemSettingsBundleId).isEmpty
        userMovedPanel = false
        autoCloseTask?.cancel()
        autoCloseTask = nil

        let p = ensurePanel()
        installWorkspaceObserversIfNeeded()
        stationaryTicks = 0
        let hadCachedHeight = cachedHeights[currentLayoutKey()] != nil
        updatePanelFrameNow(panel: p, reposition: true)
        if shouldBeVisibleForFrontmostApp() {
            p.orderFrontRegardless()
        }
        if !hadCachedHeight {
            schedulePanelSizeUpdate()
        }
        startFollowTimer(interval: 0.5)
    }

    public func refreshContent() {
        guard isSessionActive, !activePermissionId.isEmpty else { return }
        syncStatusFromProvider()
        if state.isGranted && !state.needsRestart {
            scheduleAutoCloseIfNeeded()
        }
    }

    private func syncStatusFromProvider() {
        let status = statusProvider?(activePermissionId)
        state.isGranted = status?.isGranted ?? false
        state.needsRestart = status?.needsRestart ?? false
        if let name = status?.displayName, !name.isEmpty {
            state.displayName = name
        } else {
            state.displayName = state.strings.permissionName(activePermissionId)
        }
    }

    private func scheduleAutoCloseIfNeeded() {
        if autoCloseTask == nil {
            autoCloseTask = Task { @MainActor [weak self] in
                try? await Task.sleep(for: .milliseconds(1500))
                guard !Task.isCancelled else { return }
                self?.dismiss()
            }
        }
    }

    private func shouldBeVisibleForFrontmostApp() -> Bool {
        guard let frontId = NSWorkspace.shared.frontmostApplication?.bundleIdentifier else { return true }
        if frontId == Bundle.main.bundleIdentifier { return true }
        return Self.companionFocusBundleIds.contains(frontId)
    }

    private func installWorkspaceObserversIfNeeded() {
        let wsCenter = NSWorkspace.shared.notificationCenter
        if workspaceActivateObserver == nil {
            workspaceActivateObserver = wsCenter.addObserver(
                forName: NSWorkspace.didActivateApplicationNotification,
                object: nil,
                queue: .main
            ) { [weak self] note in
                let bundleId = (note.userInfo?[NSWorkspace.applicationUserInfoKey] as? NSRunningApplication)?.bundleIdentifier
                Task { @MainActor [weak self] in
                    self?.handleFrontmostAppChanged(bundleId: bundleId)
                }
            }
        }
        if workspaceTerminateObserver == nil {
            workspaceTerminateObserver = wsCenter.addObserver(
                forName: NSWorkspace.didTerminateApplicationNotification,
                object: nil,
                queue: .main
            ) { [weak self] note in
                let bundleId = (note.userInfo?[NSWorkspace.applicationUserInfoKey] as? NSRunningApplication)?.bundleIdentifier
                Task { @MainActor [weak self] in
                    guard let self, self.isSessionActive, bundleId == Self.systemSettingsBundleId else { return }
                    if self.sawSystemSettings {
                        self.dismiss()
                    }
                }
            }
        }
    }

    private func handleFrontmostAppChanged(bundleId: String?) {
        guard isSessionActive, let p = panel else { return }
        if bundleId == Self.systemSettingsBundleId {
            sawSystemSettings = true
        }
        let allowVisible: Bool
        if let bundleId {
            allowVisible = (bundleId == Bundle.main.bundleIdentifier) || Self.companionFocusBundleIds.contains(bundleId)
        } else {
            allowVisible = true
        }
        if allowVisible {
            stationaryTicks = 0
            if currentPollInterval != 0.5 {
                startFollowTimer(interval: 0.5)
            }
            if !p.isVisible {
                p.orderFrontRegardless()
            }
            if !userMovedPanel {
                repositionNearSystemSettingsAsync(panel: p)
            }
        } else if p.isVisible {
            p.orderOut(nil)
        }
    }

    private func ensurePanel() -> PebbleFloatingGuidePanel {
        if let existing = panel {
            return existing
        }
        let content = PebblePermissionDragGuideContentView(
            state: state,
            onClose: { [weak self] in self?.dismiss() },
            onReset: { [weak self] in self?.onResetHandler?() },
            onApplyRestart: { [weak self] in self?.onApplyRestartHandler?() },
            onRevealInFinder: { [weak self] in Self.revealAppInFinder(bundleURL: self?.state.targetBundleURL) },
            onLayoutNeedsUpdate: { [weak self] in self?.schedulePanelSizeUpdate() }
        )
        let hosting = NSHostingController(rootView: content)
        // Disable automatic window sizing to avoid NSHostingView.windowDidLayout()
        // -> updateAnimatedWindowSize -> NSISEngine recursion crashes on macOS.
        hosting.sizingOptions = []
        hosting.view.translatesAutoresizingMaskIntoConstraints = true
        hosting.view.autoresizingMask = [.width, .height]
        let targetSize = computeTargetSize(hosting: hosting)
        hosting.view.frame = NSRect(origin: .zero, size: targetSize)

        let p = PebbleFloatingGuidePanel(
            contentRect: NSRect(origin: .zero, size: targetSize),
            styleMask: [.nonactivatingPanel, .borderless],
            backing: .buffered,
            defer: false
        )
        p.isFloatingPanel = true
        p.isOpaque = false
        p.backgroundColor = .clear
        p.hasShadow = true
        p.level = .floating
        p.hidesOnDeactivate = false
        p.worksWhenModal = true
        p.isMovableByWindowBackground = true
        p.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .stationary, .ignoresCycle]
        p.contentViewController = hosting
        moveObserver = NotificationCenter.default.addObserver(
            forName: NSWindow.didMoveNotification,
            object: p,
            queue: .main
        ) { [weak self] _ in
            Task { @MainActor in
                guard let self, let win = self.panel, !self.isProgrammaticMove, !self.isUpdatingFrame else { return }
                if NSEvent.pressedMouseButtons != 0,
                   self.lastAnchorFrame != .zero,
                   hypot(win.frame.origin.x - self.lastAnchorFrame.origin.x, win.frame.origin.y - self.lastAnchorFrame.origin.y) > 8 {
                    self.userMovedPanel = true
                }
            }
        }
        hostingController = hosting
        panel = p
        return p
    }

    private func currentLayoutKey() -> String {
        "\(activePermissionId)|\(state.isGranted)|\(state.needsRestart)"
    }

    private func computeTargetSize(hosting: NSHostingController<PebblePermissionDragGuideContentView>) -> NSSize {
        let key = currentLayoutKey()
        if let cached = cachedHeights[key] {
            return NSSize(width: Self.panelWidth, height: cached)
        }
        let fitting = hosting.sizeThatFits(in: CGSize(width: Self.panelWidth, height: Self.maxPanelHeight))
        let rawH = fitting.height.isFinite ? ceil(fitting.height) : Self.minPanelHeight
        let clampedH = min(max(rawH, Self.minPanelHeight), Self.maxPanelHeight)
        if !activePermissionId.isEmpty {
            cachedHeights[key] = clampedH
        }
        return NSSize(width: Self.panelWidth, height: clampedH)
    }

    private func schedulePanelSizeUpdate() {
        pendingResizeTask?.cancel()
        pendingResizeTask = Task { @MainActor [weak self] in
            await Task.yield()
            guard !Task.isCancelled, let self, let p = self.panel, p.isVisible, !self.activePermissionId.isEmpty else { return }
            self.updatePanelFrameNow(panel: p, reposition: !self.userMovedPanel)
        }
    }

    private func updatePanelFrameNow(panel p: PebbleFloatingGuidePanel, reposition: Bool) {
        guard !isUpdatingFrame, let hosting = hostingController else { return }
        isUpdatingFrame = true
        defer { isUpdatingFrame = false }

        let targetSize = computeTargetSize(hosting: hosting)
        let curFrame = p.frame
        let sizeChanged = abs(curFrame.size.width - targetSize.width) > 1 || abs(curFrame.size.height - targetSize.height) > 1
        if sizeChanged {
            let newOriginY = curFrame.maxY - targetSize.height
            let resizedFrame = NSRect(origin: NSPoint(x: curFrame.origin.x, y: newOriginY), size: targetSize)
            isProgrammaticMove = true
            p.setFrame(resizedFrame, display: true, animate: false)
            hosting.view.frame = NSRect(origin: .zero, size: targetSize)
            isProgrammaticMove = false
        }
        if reposition {
            repositionNearSystemSettingsAsync(panel: p)
        }
    }

    public func dismiss() {
        isSessionActive = false
        followTimer?.invalidate()
        followTimer = nil
        autoCloseTask?.cancel()
        autoCloseTask = nil
        pendingResizeTask?.cancel()
        pendingResizeTask = nil
        positionTask?.cancel()
        positionTask = nil
        activePermissionId = ""
        state.permissionId = ""
        panel?.orderOut(nil)
    }

    private func startFollowTimer(interval: TimeInterval = 0.5) {
        followTimer?.invalidate()
        currentPollInterval = interval
        followTimer = Timer.scheduledTimer(withTimeInterval: interval, repeats: true) { [weak self] _ in
            Task { @MainActor in
                self?.tick()
            }
        }
    }

    private func tick() {
        guard isSessionActive, let p = panel, !activePermissionId.isEmpty else {
            dismiss()
            return
        }
        syncStatusFromProvider()
        let settingsApps = NSRunningApplication.runningApplications(withBundleIdentifier: Self.systemSettingsBundleId)
        if !settingsApps.isEmpty {
            sawSystemSettings = true
        } else if sawSystemSettings {
            dismiss()
            return
        } else if Date().timeIntervalSince(shownAt) > 90 {
            dismiss()
            return
        }
        if p.isVisible && !userMovedPanel {
            let pids = Set(settingsApps.map { $0.processIdentifier })
            repositionNearSystemSettingsAsync(panel: p, settingsPIDs: pids)
        }
        if state.isGranted && !state.needsRestart {
            scheduleAutoCloseIfNeeded()
        }
    }

    private func repositionNearSystemSettingsAsync(panel: NSPanel, settingsPIDs: Set<pid_t>? = nil) {
        let pids = settingsPIDs ?? Set(
            NSRunningApplication.runningApplications(withBundleIdentifier: Self.systemSettingsBundleId)
                .map { $0.processIdentifier }
        )
        let primaryHeight = (NSScreen.screens.first(where: { $0.frame.origin == .zero }) ?? NSScreen.screens.first)?.frame.height
        positionTask?.cancel()
        positionTask = Task { @MainActor [weak self] in
            let settingsRect: NSRect?
            if !pids.isEmpty, let primaryHeight {
                settingsRect = await Task.detached(priority: .utility) {
                    Self.findSystemSettingsWindowFrame(settingsPIDs: pids, primaryHeight: primaryHeight)
                }.value
            } else {
                settingsRect = nil
            }
            guard !Task.isCancelled, let self, self.isSessionActive, let p = self.panel, !self.userMovedPanel else { return }
            self.applyPosition(panel: p, settingsRect: settingsRect)
        }
    }

    private func applyPosition(panel: NSPanel, settingsRect: NSRect?) {
        guard !isUpdatingFrame else { return }
        let size = panel.frame.size
        guard size.width.isFinite, size.height.isFinite, size.width > 0, size.height > 0 else { return }
        let fallbackScreen = NSScreen.main ?? NSScreen.screens.first
        let fallbackVisible = fallbackScreen?.visibleFrame ?? NSRect(x: 0, y: 0, width: 1440, height: 900)
        var origin = NSPoint(
            x: fallbackVisible.maxX - size.width - 28,
            y: fallbackVisible.maxY - size.height - 64
        )
        var nextSide: PebblePermissionDragGuideState.DockSide = .floating

        if let settingsRect {
            let center = NSPoint(x: settingsRect.midX, y: settingsRect.midY)
            let screen = NSScreen.screens.first(where: { $0.frame.contains(center) }) ?? fallbackScreen
            let visible = screen?.visibleFrame ?? fallbackVisible
            let gap: CGFloat = 14
            let rightX = settingsRect.maxX + gap
            let leftX = settingsRect.minX - size.width - gap
            let targetY = min(max(settingsRect.maxY - size.height - 64, visible.minY + 16), visible.maxY - size.height - 16)
            if rightX + size.width <= visible.maxX - 8 {
                origin = NSPoint(x: rightX, y: targetY)
                nextSide = .rightOfSettings
            } else if leftX >= visible.minX + 8 {
                origin = NSPoint(x: leftX, y: targetY)
                nextSide = .leftOfSettings
            } else {
                origin = NSPoint(
                    x: visible.maxX - size.width - 16,
                    y: targetY
                )
                nextSide = .floating
            }
        }

        if state.dockSide != nextSide {
            state.dockSide = nextSide
        }

        let targetFrame = NSRect(origin: origin, size: size)
        if hypot(panel.frame.origin.x - targetFrame.origin.x, panel.frame.origin.y - targetFrame.origin.y) > 2 {
            stationaryTicks = 0
            if currentPollInterval != 0.5 {
                startFollowTimer(interval: 0.5)
            }
            lastAnchorFrame = targetFrame
            isProgrammaticMove = true
            panel.setFrameOrigin(origin)
            isProgrammaticMove = false
        } else {
            stationaryTicks += 1
            if stationaryTicks >= 3 && currentPollInterval < 1.5 {
                startFollowTimer(interval: 1.5)
            }
        }
    }

    nonisolated private static func findSystemSettingsWindowFrame(settingsPIDs: Set<pid_t>, primaryHeight: CGFloat) -> NSRect? {
        guard let list = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID) as? [[String: Any]] else {
            return nil
        }
        var bestRect: NSRect? = nil
        var bestArea: CGFloat = 0
        for info in list {
            guard let pid = info[kCGWindowOwnerPID as String] as? pid_t,
                  settingsPIDs.contains(pid),
                  let layer = info[kCGWindowLayer as String] as? Int, layer == 0,
                  let bounds = info[kCGWindowBounds as String] as? [String: CGFloat],
                  let x = bounds["X"], let y = bounds["Y"], let w = bounds["Width"], let h = bounds["Height"],
                  w >= 400, h >= 300 else {
                continue
            }
            let area = w * h
            if area > bestArea {
                bestArea = area
                let cocoaY = primaryHeight - y - h
                bestRect = NSRect(x: x, y: cocoaY, width: w, height: h)
            }
        }
        return bestRect
    }
}

private struct PebbleDraggableAppBundleIcon: NSViewRepresentable {
    let bundleURL: URL

    func makeNSView(context: Context) -> PebbleDraggableAppIconNSView {
        PebbleDraggableAppIconNSView(bundleURL: bundleURL)
    }

    func updateNSView(_ nsView: PebbleDraggableAppIconNSView, context: Context) {
        nsView.updateBundleURL(bundleURL)
    }
}

private final class PebbleDraggableAppIconNSView: NSView, NSDraggingSource {
    private(set) var bundleURL: URL
    private let imageView = NSImageView()
    private var cachedIcon: NSImage?
    private var mouseDownPoint: NSPoint?
    private var cursorPushed = false

    override var mouseDownCanMoveWindow: Bool { false }

    override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }

    init(bundleURL: URL) {
        self.bundleURL = bundleURL
        super.init(frame: NSRect(x: 0, y: 0, width: 64, height: 64))
        imageView.imageScaling = .scaleProportionallyUpOrDown
        imageView.frame = bounds
        imageView.autoresizingMask = [.width, .height]
        addSubview(imageView)
        refreshIcon()
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) has not been implemented") }

    func updateBundleURL(_ url: URL) {
        guard bundleURL != url else { return }
        bundleURL = url
        refreshIcon()
    }

    private func resolveIcon() -> NSImage {
        if bundleURL.standardizedFileURL == Bundle.main.bundleURL.standardizedFileURL,
           let appIcon = NSApp?.applicationIconImage {
            return (appIcon.copy() as? NSImage) ?? appIcon
        }
        return NSWorkspace.shared.icon(forFile: bundleURL.path)
    }

    private func refreshIcon() {
        let icon = resolveIcon()
        icon.size = NSSize(width: 60, height: 60)
        cachedIcon = icon
        imageView.image = icon
    }

    override func layout() {
        super.layout()
        imageView.frame = bounds
    }

    override func viewWillMove(toWindow newWindow: NSWindow?) {
        super.viewWillMove(toWindow: newWindow)
        if newWindow == nil {
            popCursorIfNeeded()
            mouseDownPoint = nil
        }
    }

    private func popCursorIfNeeded() {
        guard cursorPushed else { return }
        cursorPushed = false
        NSCursor.pop()
    }

    override func resetCursorRects() {
        addCursorRect(bounds, cursor: .openHand)
    }

    override func mouseDown(with event: NSEvent) {
        mouseDownPoint = convert(event.locationInWindow, from: nil)
        if !cursorPushed {
            cursorPushed = true
            NSCursor.closedHand.push()
        }
    }

    override func mouseUp(with event: NSEvent) {
        mouseDownPoint = nil
        popCursorIfNeeded()
    }

    override func mouseDragged(with event: NSEvent) {
        guard let start = mouseDownPoint else { return }
        let cur = convert(event.locationInWindow, from: nil)
        if hypot(cur.x - start.x, cur.y - start.y) < 3 { return }
        mouseDownPoint = nil
        popCursorIfNeeded()

        let item = NSDraggingItem(pasteboardWriter: bundleURL as NSURL)
        let icon = cachedIcon ?? resolveIcon()
        icon.size = NSSize(width: 60, height: 60)
        item.setDraggingFrame(bounds, contents: icon)
        beginDraggingSession(with: [item], event: event, source: self)
    }

    func draggingSession(_ session: NSDraggingSession, sourceOperationMaskFor context: NSDraggingContext) -> NSDragOperation {
        [.copy, .generic]
    }
}

private struct PebblePermissionDragGuideContentView: View {
    let state: PebblePermissionDragGuideState
    let onClose: () -> Void
    let onReset: () -> Void
    let onApplyRestart: () -> Void
    let onRevealInFinder: () -> Void
    let onLayoutNeedsUpdate: () -> Void

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.pebbleEnergyBudget) private var energyBudget
    @State private var pulse = false

    private var contentLayoutKey: String {
        "\(state.permissionId)|\(state.isGranted)|\(state.needsRestart)"
    }

    private var titleText: String {
        state.strings.titleFormat.replacingOccurrences(of: "{name}", with: state.displayName)
    }

    private var directionIconName: String {
        switch state.dockSide {
        case .rightOfSettings: return "arrow.left"
        case .leftOfSettings: return "arrow.right"
        case .floating: return "arrow.up.left.and.arrow.down.right"
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(spacing: 8) {
                Image(systemName: state.isGranted ? "checkmark.circle.fill" : "hand.draw.fill")
                    .font(.system(size: 13, weight: .semibold))
                    .foregroundStyle(state.isGranted ? Color.green : Color.accentColor)
                    .accessibilityHidden(true)
                Text(titleText)
                    .font(.system(size: 13, weight: .semibold))
                    .lineLimit(1)
                Spacer(minLength: 4)
                Button(action: onClose) {
                    Image(systemName: "xmark")
                        .font(.system(size: 11, weight: .semibold))
                        .foregroundStyle(.secondary)
                        .frame(minWidth: 28, minHeight: 28)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(state.strings.closeLabel)
                .help(state.strings.closeLabel)
            }

            if state.isGranted && !state.needsRestart {
                HStack(spacing: 10) {
                    Image(systemName: "checkmark.seal.fill")
                        .font(.system(size: 18, weight: .regular))
                        .foregroundStyle(Color.green)
                        .accessibilityHidden(true)
                    Text(state.strings.granted)
                        .font(.system(size: 12, weight: .medium))
                        .foregroundStyle(.primary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(12)
                .background(.green.opacity(0.10), in: RoundedRectangle(cornerRadius: 12, style: .continuous))
            } else if state.isGranted && state.needsRestart {
                VStack(alignment: .leading, spacing: 8) {
                    Text(state.strings.needsRestart)
                        .font(.system(size: 12))
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                    Button(state.strings.relaunchButton, action: onApplyRestart)
                        .buttonStyle(.borderedProminent)
                        .tint(.accentColor)
                        .controlSize(.regular)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(12)
                .background(.orange.opacity(0.10), in: RoundedRectangle(cornerRadius: 12, style: .continuous))
            } else {
                HStack(spacing: 14) {
                    ZStack(alignment: .bottomTrailing) {
                        PebbleDraggableAppBundleIcon(bundleURL: state.targetBundleURL)
                            .frame(width: 64, height: 64)
                            .padding(8)
                            .background(
                                RoundedRectangle(cornerRadius: 16, style: .continuous)
                                    .fill(Color.accentColor.opacity(pulse ? 0.16 : 0.07))
                                    .overlay(
                                        RoundedRectangle(cornerRadius: 16, style: .continuous)
                                            .strokeBorder(style: StrokeStyle(lineWidth: 1.5, dash: [5, 4]))
                                            .foregroundStyle(Color.accentColor.opacity(pulse ? 0.85 : 0.40))
                                            .allowsHitTesting(false)
                                    )
                            )
                        Image(systemName: directionIconName)
                            .font(.system(size: 11, weight: .bold))
                            .foregroundStyle(.white)
                            .frame(width: 22, height: 22)
                            .background(Color.accentColor, in: Circle())
                            .shadow(color: .black.opacity(0.22), radius: 3, y: 1)
                            .offset(x: 4, y: 4)
                            .allowsHitTesting(false)
                    }
                    .animation(
                        (!reduceMotion && energyBudget.allowsPrimaryAnimation && pulse)
                            ? .easeInOut(duration: 1.2).repeatForever(autoreverses: true)
                            : nil,
                        value: pulse
                    )

                    VStack(alignment: .leading, spacing: 5) {
                        Text(state.strings.badge)
                            .font(.system(size: 12, weight: .semibold))
                            .fixedSize(horizontal: false, vertical: true)
                        Text(state.strings.hint)
                            .font(.system(size: 11))
                            .foregroundStyle(.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                .task(id: !reduceMotion && energyBudget.allowsPrimaryAnimation) {
                    let active = !reduceMotion && energyBudget.allowsPrimaryAnimation
                    guard active else {
                        pulse = false
                        return
                    }
                    pulse = false
                    await Task.yield()
                    guard !Task.isCancelled else { return }
                    pulse = true
                }
                .onDisappear { pulse = false }
            }

            Divider()

            HStack(spacing: 8) {
                Button(state.strings.resetButton, action: onReset)
                    .buttonStyle(.bordered)
                    .controlSize(.regular)
                Spacer(minLength: 4)
                Button(state.strings.revealButton, action: onRevealInFinder)
                    .buttonStyle(.borderless)
                    .controlSize(.regular)
                    .foregroundStyle(.secondary)
            }
        }
        .padding(16)
        .frame(width: 336)
        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 18, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 18, style: .continuous)
                .strokeBorder(.primary.opacity(0.14), lineWidth: 1)
                .allowsHitTesting(false)
        )
        .onChange(of: contentLayoutKey) { _, _ in
            onLayoutNeedsUpdate()
        }
    }
}
#else
@MainActor
public final class PebblePermissionDragGuidePanel {
    public static let shared = PebblePermissionDragGuidePanel()
    public static func supports(_ permissionId: String) -> Bool { false }
    public static func revealRunningAppInFinder() {}
    public static func revealAppInFinder(bundleURL: URL? = nil) {}
    public static func bundleDisplayName(for bundleURL: URL) -> String? {
        PebblePermissionDragGuideBundleInfo.displayName(for: bundleURL)
    }
    public func show(
        for permissionId: String,
        strings: PebblePermissionDragGuideStrings = .default(),
        targetBundleURL: URL? = nil,
        statusProvider: (@MainActor (String) -> PebblePermissionDragGuideStatus?)? = nil,
        onReset: (() -> Void)? = nil,
        onApplyRestart: (() -> Void)? = nil
    ) {}
    public func refreshContent() {}
    public func dismiss() {}
}
#endif
