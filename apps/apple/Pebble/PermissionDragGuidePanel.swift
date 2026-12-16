import SwiftUI

#if os(macOS) // nativecheck:allow
import AppKit
import CoreGraphics

private final class FloatingGuidePanel: NSPanel {
    override var canBecomeKey: Bool { false }
    override var canBecomeMain: Bool { false }
}

@MainActor @Observable
final class PermissionDragGuideState {
    enum DockSide {
        case rightOfSettings
        case leftOfSettings
        case floating
    }
    var permissionId: String = ""
    var dockSide: DockSide = .floating
}

@MainActor
final class PermissionDragGuidePanel {
    static let shared = PermissionDragGuidePanel()
    static let supportedPermissionIds: Set<String> = ["screen_recording", "accessibility", "full_disk_access"]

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

    private let state = PermissionDragGuideState()
    private var panel: FloatingGuidePanel?
    private var hostingController: NSHostingController<PermissionDragGuideContentView>?
    private var moveObserver: NSObjectProtocol?
    private var workspaceActivateObserver: NSObjectProtocol?
    private var workspaceTerminateObserver: NSObjectProtocol?
    private var followTimer: Timer?
    private var autoCloseTask: Task<Void, Never>?
    private var pendingResizeTask: Task<Void, Never>?
    private var positionTask: Task<Void, Never>?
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
    private(set) var activePermissionId: String = ""

    private init() {}

    static func supports(_ permissionId: String) -> Bool {
        supportedPermissionIds.contains(permissionId)
    }

    func show(for permissionId: String, onReset: (() -> Void)? = nil, onApplyRestart: (() -> Void)? = nil) {
        guard Self.supports(permissionId) else { return }
        activePermissionId = permissionId
        state.permissionId = permissionId
        isSessionActive = true
        shownAt = Date()
        sawSystemSettings = !NSRunningApplication.runningApplications(withBundleIdentifier: Self.systemSettingsBundleId).isEmpty
        userMovedPanel = false
        autoCloseTask?.cancel()
        autoCloseTask = nil
        onResetHandler = onReset ?? {
            Task { @MainActor in
                let perms = PermissionsManager.shared
                if let item = perms.items.first(where: { $0.id == permissionId }) {
                    await perms.requestItem(item, openSettings: false, reset: true)
                } else if let hub = perms.fallbackHub, hub.isConnected {
                    _ = try? await hub.requestDesktopPermission(target: "local", permission: permissionId, openSettings: false, reset: true)
                    await perms.refresh(silent: true)
                }
            }
        }
        onApplyRestartHandler = onApplyRestart ?? {
            Task { @MainActor in
                await PermissionsManager.shared.applyPermissionsOrRelaunch()
            }
        }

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

    private func ensurePanel() -> FloatingGuidePanel {
        if let existing = panel {
            return existing
        }
        let content = PermissionDragGuideContentView(
            state: state,
            onClose: { [weak self] in self?.dismiss() },
            onReset: { [weak self] in self?.onResetHandler?() },
            onApplyRestart: { [weak self] in self?.onApplyRestartHandler?() },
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

        let p = FloatingGuidePanel(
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
        let item = PermissionsManager.shared.items.first { $0.id == activePermissionId }
        let granted = item?.status == .granted
        let needsRestart = item?.needsRestart == true
        return "\(activePermissionId)|\(granted)|\(needsRestart)"
    }

    private func computeTargetSize(hosting: NSHostingController<PermissionDragGuideContentView>) -> NSSize {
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

    private func updatePanelFrameNow(panel p: FloatingGuidePanel, reposition: Bool) {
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

    func dismiss() {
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
        if let item = PermissionsManager.shared.items.first(where: { $0.id == activePermissionId }),
           item.status == .granted, !item.needsRestart {
            if autoCloseTask == nil {
                autoCloseTask = Task { @MainActor [weak self] in
                    try? await Task.sleep(for: .milliseconds(1500))
                    guard !Task.isCancelled else { return }
                    self?.dismiss()
                }
            }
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
        var nextSide: PermissionDragGuideState.DockSide = .floating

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
                // Convert CG top-left origin to AppKit bottom-left origin.
                let cocoaY = primaryHeight - y - h
                bestRect = NSRect(x: x, y: cocoaY, width: w, height: h)
            }
        }
        return bestRect
    }
}

private struct DraggableAppBundleIcon: NSViewRepresentable {
    let bundleURL: URL

    func makeNSView(context: Context) -> DraggableAppIconNSView {
        DraggableAppIconNSView(bundleURL: bundleURL)
    }

    func updateNSView(_ nsView: DraggableAppIconNSView, context: Context) {
        nsView.updateBundleURL(bundleURL)
    }
}

private final class DraggableAppIconNSView: NSView, NSDraggingSource {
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

    private func refreshIcon() {
        let icon = NSWorkspace.shared.icon(forFile: bundleURL.path)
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
        let icon = cachedIcon ?? NSWorkspace.shared.icon(forFile: bundleURL.path)
        icon.size = NSSize(width: 60, height: 60)
        item.setDraggingFrame(bounds, contents: icon)
        beginDraggingSession(with: [item], event: event, source: self)
    }

    func draggingSession(_ session: NSDraggingSession, sourceOperationMaskFor context: NSDraggingContext) -> NSDragOperation {
        [.copy, .generic]
    }
}

private struct PermissionDragGuideContentView: View {
    let state: PermissionDragGuideState
    let onClose: () -> Void
    let onReset: () -> Void
    let onApplyRestart: () -> Void
    let onLayoutNeedsUpdate: () -> Void

    private let perms = PermissionsManager.shared
    @State private var pulse = false

    private var permissionId: String { state.permissionId }
    private var contentLayoutKey: String { "\(permissionId)|\(isGranted)|\(needsRestart)" }

    private var currentItem: UnboxPermissionItem? {
        perms.items.first { $0.id == permissionId }
    }

    private var permissionDisplayName: String {
        let key = "deskPermName_\(permissionId)"
        let localized = L.t(key)
        if localized != key { return localized }
        return currentItem?.fallbackTitle ?? permissionId
    }

    private var isGranted: Bool { currentItem?.status == .granted }
    private var needsRestart: Bool { currentItem?.needsRestart == true }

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
                Image(systemName: isGranted ? "checkmark.circle.fill" : "hand.draw.fill")
                    .font(AppFont.font(.body, weight: .semibold))
                    .foregroundStyle(isGranted ? Color.green : Color.accentColor)
                    .accessibilityHidden(true)
                Text(L.t("permDragGuideTitle", ["name": permissionDisplayName]))
                    .font(AppFont.font(.body, weight: .semibold))
                    .lineLimit(1)
                Spacer(minLength: 4)
                Button(action: onClose) {
                    Image(systemName: "xmark")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(.secondary)
                        .hubTouchTarget()
                }
                .buttonStyle(.plain)
                .accessibilityLabel(L.t("close"))
                .help(L.t("close"))
            }

            if isGranted && !needsRestart {
                HStack(spacing: 10) {
                    Image(systemName: "checkmark.seal.fill")
                        .font(AppFont.font(.hero, weight: .regular))
                        .foregroundStyle(Color.green)
                        .accessibilityHidden(true)
                    Text(L.t("permDragGuideGranted"))
                        .font(AppFont.font(.secondary, weight: .medium))
                        .foregroundStyle(.primary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(12)
                .background(.green.opacity(0.10), in: RoundedRectangle(cornerRadius: 12, style: .continuous))
            } else if isGranted && needsRestart {
                VStack(alignment: .leading, spacing: 8) {
                    Text(L.t("permDragGuideNeedsRestart"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                    Button(L.t("permDragGuideRelaunchBtn"), action: onApplyRestart)
                        .buttonStyle(.borderedProminent)
                        .tint(.accentColor)
                        .hubProminentForeground(disabled: false)
                        .controlSize(platformControlSize)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(12)
                .background(.orange.opacity(0.10), in: RoundedRectangle(cornerRadius: 12, style: .continuous))
            } else {
                HStack(spacing: 14) {
                    ZStack(alignment: .bottomTrailing) {
                        DraggableAppBundleIcon(bundleURL: Bundle.main.bundleURL)
                            .frame(width: 64, height: 64)
                            .padding(8)
                            .background(
                                RoundedRectangle(cornerRadius: 16, style: .continuous)
                                    .fill(Color.accentColor.opacity(pulse ? 0.16 : 0.07))
                                    .overlay(
                                        RoundedRectangle(cornerRadius: 16, style: .continuous)
                                            .strokeBorder(style: StrokeStyle(lineWidth: 1.5, dash: [5, 4]))
                                            .foregroundStyle(Color.accentColor.opacity(pulse ? 0.85 : 0.40))
                                    )
                            )
                        Image(systemName: directionIconName)
                            .font(AppFont.font(.caption, weight: .bold))
                            .foregroundStyle(.white)
                            .frame(width: 22, height: 22)
                            .background(Color.accentColor, in: Circle())
                            .shadow(color: .black.opacity(0.22), radius: 3, y: 1)
                            .offset(x: 4, y: 4)
                            .allowsHitTesting(false)
                    }
                    .animation(.easeInOut(duration: 1.2).repeatForever(autoreverses: true), value: pulse)

                    VStack(alignment: .leading, spacing: 5) {
                        Text(L.t("permDragGuideBadge"))
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .fixedSize(horizontal: false, vertical: true)
                        Text(L.t("permDragGuideHint"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                .onAppear { pulse = true }
                .onDisappear { pulse = false }
            }

            Divider()

            HStack(spacing: 8) {
                Button(L.t("permDragGuideResetBtn"), action: onReset)
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                Spacer(minLength: 4)
                Button(L.t("permDragGuideRevealBtn")) {
                    platformRevealRunningAppInFinder()
                }
                .buttonStyle(.borderless)
                .controlSize(platformControlSize)
                .foregroundStyle(.secondary)
            }
        }
        .padding(16)
        .frame(width: 336)
        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 18, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 18, style: .continuous)
                .strokeBorder(.primary.opacity(0.14), lineWidth: 1)
        )
        .onChange(of: contentLayoutKey) { _, _ in
            onLayoutNeedsUpdate()
        }
    }
}
#else
@MainActor
final class PermissionDragGuidePanel {
    static let shared = PermissionDragGuidePanel()
    static func supports(_ permissionId: String) -> Bool { false }
    func show(for permissionId: String, onReset: (() -> Void)? = nil, onApplyRestart: (() -> Void)? = nil) {}
    func dismiss() {}
}
#endif
