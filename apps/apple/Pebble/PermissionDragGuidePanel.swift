import SwiftUI

#if os(macOS) // nativecheck:allow
import AppKit
import CoreGraphics

@MainActor
final class PermissionDragGuidePanel {
    static let shared = PermissionDragGuidePanel()
    static let supportedPermissionIds: Set<String> = ["screen_recording", "accessibility", "full_disk_access"]

    private var panel: NSPanel?
    private var followTimer: Timer?
    private var autoCloseTask: Task<Void, Never>?
    private var shownAt: Date = .distantPast
    private var userMovedPanel = false
    private var lastAnchorFrame: NSRect = .zero
    private(set) var activePermissionId: String = ""

    private init() {}

    static func supports(_ permissionId: String) -> Bool {
        supportedPermissionIds.contains(permissionId)
    }

    func show(for permissionId: String, onReset: (() -> Void)? = nil, onApplyRestart: (() -> Void)? = nil) {
        guard Self.supports(permissionId) else { return }
        activePermissionId = permissionId
        shownAt = Date()
        userMovedPanel = false
        autoCloseTask?.cancel()
        autoCloseTask = nil

        let content = PermissionDragGuideContentView(
            permissionId: permissionId,
            onClose: { [weak self] in self?.dismiss() },
            onReset: onReset ?? {
                Task { @MainActor in
                    let perms = PermissionsManager.shared
                    if let item = perms.items.first(where: { $0.id == permissionId }) {
                        await perms.requestItem(item, openSettings: false, reset: true)
                    } else if let hub = perms.fallbackHub, hub.isConnected {
                        _ = try? await hub.requestDesktopPermission(target: "local", permission: permissionId, openSettings: false, reset: true)
                        await perms.refresh(silent: true)
                    }
                }
            },
            onApplyRestart: onApplyRestart ?? {
                Task { @MainActor in
                    await PermissionsManager.shared.applyPermissionsOrRelaunch()
                }
            }
        )

        let hosting = NSHostingController(rootView: content)
        let targetSize = NSSize(width: 284, height: 244)
        hosting.view.frame = NSRect(origin: .zero, size: targetSize)

        let p: NSPanel
        if let existing = panel {
            p = existing
            p.contentViewController = hosting
            p.setContentSize(targetSize)
        } else {
            p = NSPanel(
                contentRect: NSRect(origin: .zero, size: targetSize),
                styleMask: [.nonactivatingPanel, .borderless],
                backing: .buffered,
                defer: false
            )
            p.isOpaque = false
            p.backgroundColor = .clear
            p.hasShadow = true
            p.level = .floating
            p.hidesOnDeactivate = false
            p.isMovableByWindowBackground = true
            p.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .transient]
            p.contentViewController = hosting
            NotificationCenter.default.addObserver(
                forName: NSWindow.didMoveNotification,
                object: p,
                queue: .main
            ) { [weak self] _ in
                Task { @MainActor in
                    guard let self, let win = self.panel else { return }
                    if self.lastAnchorFrame != .zero,
                       hypot(win.frame.origin.x - self.lastAnchorFrame.origin.x, win.frame.origin.y - self.lastAnchorFrame.origin.y) > 8 {
                        self.userMovedPanel = true
                    }
                }
            }
            panel = p
        }

        positionNearSystemSettings(panel: p)
        p.orderFrontRegardless()
        startFollowTimer()
    }

    func dismiss() {
        followTimer?.invalidate()
        followTimer = nil
        autoCloseTask?.cancel()
        autoCloseTask = nil
        activePermissionId = ""
        panel?.orderOut(nil)
    }

    private func startFollowTimer() {
        followTimer?.invalidate()
        followTimer = Timer.scheduledTimer(withTimeInterval: 0.4, repeats: true) { [weak self] _ in
            Task { @MainActor in
                self?.tick()
            }
        }
    }

    private func tick() {
        guard let p = panel, p.isVisible, !activePermissionId.isEmpty else {
            dismiss()
            return
        }
        let settingsRunning = !NSRunningApplication.runningApplications(withBundleIdentifier: "com.apple.systempreferences").isEmpty
        if !settingsRunning && Date().timeIntervalSince(shownAt) > 2.5 {
            dismiss()
            return
        }
        if !userMovedPanel {
            positionNearSystemSettings(panel: p)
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

    private func positionNearSystemSettings(panel: NSPanel) {
        let size = panel.frame.size
        let screen = NSScreen.main ?? NSScreen.screens.first
        let visible = screen?.visibleFrame ?? NSRect(x: 0, y: 0, width: 1440, height: 900)
        var origin = NSPoint(
            x: visible.maxX - size.width - 28,
            y: visible.maxY - size.height - 64
        )

        if let settingsRect = findSystemSettingsWindowFrame() {
            let gap: CGFloat = 14
            let rightX = settingsRect.maxX + gap
            let leftX = settingsRect.minX - size.width - gap
            let targetY = min(max(settingsRect.maxY - size.height - 48, visible.minY + 16), visible.maxY - size.height - 16)
            if rightX + size.width <= visible.maxX - 8 {
                origin = NSPoint(x: rightX, y: targetY)
            } else if leftX >= visible.minX + 8 {
                origin = NSPoint(x: leftX, y: targetY)
            }
        }

        let targetFrame = NSRect(origin: origin, size: size)
        if hypot(panel.frame.origin.x - targetFrame.origin.x, panel.frame.origin.y - targetFrame.origin.y) > 2 {
            lastAnchorFrame = targetFrame
            panel.setFrameOrigin(origin)
        }
    }

    private func findSystemSettingsWindowFrame() -> NSRect? {
        guard let list = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID) as? [[String: Any]] else {
            return nil
        }
        let settingsPIDs = Set(NSRunningApplication.runningApplications(withBundleIdentifier: "com.apple.systempreferences").map { $0.processIdentifier })
        guard !settingsPIDs.isEmpty, let primaryHeight = NSScreen.screens.first?.frame.height else { return nil }
        for info in list {
            guard let pid = info[kCGWindowOwnerPID as String] as? pid_t,
                  settingsPIDs.contains(pid),
                  let layer = info[kCGWindowLayer as String] as? Int, layer == 0,
                  let bounds = info[kCGWindowBounds as String] as? [String: CGFloat],
                  let x = bounds["X"], let y = bounds["Y"], let w = bounds["Width"], let h = bounds["Height"],
                  w >= 400, h >= 300 else {
                continue
            }
            // Convert CG top-left origin to AppKit bottom-left origin.
            let cocoaY = primaryHeight - y - h
            return NSRect(x: x, y: cocoaY, width: w, height: h)
        }
        return nil
    }
}

private struct DraggableAppBundleIcon: NSViewRepresentable {
    let bundleURL: URL

    func makeNSView(context: Context) -> DraggableAppIconNSView {
        DraggableAppIconNSView(bundleURL: bundleURL)
    }

    func updateNSView(_ nsView: DraggableAppIconNSView, context: Context) {
        nsView.bundleURL = bundleURL
    }
}

private final class DraggableAppIconNSView: NSView, NSDraggingSource {
    var bundleURL: URL
    private let imageView = NSImageView()
    private var mouseDownPoint: NSPoint?

    init(bundleURL: URL) {
        self.bundleURL = bundleURL
        super.init(frame: NSRect(x: 0, y: 0, width: 58, height: 58))
        let icon = NSWorkspace.shared.icon(forFile: bundleURL.path)
        icon.size = NSSize(width: 56, height: 56)
        imageView.image = icon
        imageView.imageScaling = .scaleProportionallyUpOrDown
        imageView.translatesAutoresizingMaskIntoConstraints = false
        addSubview(imageView)
        NSLayoutConstraint.activate([
            imageView.leadingAnchor.constraint(equalTo: leadingAnchor),
            imageView.trailingAnchor.constraint(equalTo: trailingAnchor),
            imageView.topAnchor.constraint(equalTo: topAnchor),
            imageView.bottomAnchor.constraint(equalTo: bottomAnchor)
        ])
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) has not been implemented") }

    override func resetCursorRects() {
        addCursorRect(bounds, cursor: .openHand)
    }

    override func mouseDown(with event: NSEvent) {
        mouseDownPoint = convert(event.locationInWindow, from: nil)
    }

    override func mouseDragged(with event: NSEvent) {
        guard let start = mouseDownPoint else { return }
        let cur = convert(event.locationInWindow, from: nil)
        if hypot(cur.x - start.x, cur.y - start.y) < 3 { return }
        mouseDownPoint = nil

        let item = NSDraggingItem(pasteboardWriter: bundleURL as NSURL)
        let icon = NSWorkspace.shared.icon(forFile: bundleURL.path)
        icon.size = NSSize(width: 56, height: 56)
        item.setDraggingFrame(bounds, contents: icon)
        beginDraggingSession(with: [item], event: event, source: self)
    }

    func draggingSession(_ session: NSDraggingSession, sourceOperationMaskFor context: NSDraggingContext) -> NSDragOperation {
        [.copy, .generic]
    }
}

private struct PermissionDragGuideContentView: View {
    let permissionId: String
    let onClose: () -> Void
    let onReset: () -> Void
    let onApplyRestart: () -> Void

    private let perms = PermissionsManager.shared
    @State private var pulse = false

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
                    DraggableAppBundleIcon(bundleURL: Bundle.main.bundleURL)
                        .frame(width: 58, height: 58)
                        .padding(6)
                        .background(
                            RoundedRectangle(cornerRadius: 14, style: .continuous)
                                .fill(Color.accentColor.opacity(pulse ? 0.14 : 0.06))
                                .overlay(
                                    RoundedRectangle(cornerRadius: 14, style: .continuous)
                                        .strokeBorder(style: StrokeStyle(lineWidth: 1.5, dash: [5, 4]))
                                        .foregroundStyle(Color.accentColor.opacity(pulse ? 0.75 : 0.35))
                                )
                        )
                        .animation(.easeInOut(duration: 1.2).repeatForever(autoreverses: true), value: pulse)
                    VStack(alignment: .leading, spacing: 4) {
                        Text(L.t("permDragGuideBadge"))
                            .font(AppFont.font(.secondary, weight: .semibold))
                        Text(L.t("permDragGuideHint"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                .onAppear { pulse = true }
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
        .padding(14)
        .frame(width: 284)
        .background(.ultraThickMaterial, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 16, style: .continuous)
                .strokeBorder(.primary.opacity(0.12), lineWidth: 1)
        )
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
