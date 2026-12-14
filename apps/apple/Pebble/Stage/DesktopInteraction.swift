import SwiftUI

enum DesktopPointerMode: String, CaseIterable, Sendable {
    case directTouch = "direct"
    case trackpad = "trackpad"

    private static let storageKey = "pebble.desktopPointerMode"

    static func loadPersisted() -> DesktopPointerMode {
        guard let raw = UserDefaults.standard.string(forKey: storageKey),
              let mode = DesktopPointerMode(rawValue: raw) else {
            return .directTouch
        }
        return mode
    }

    func persist() {
        UserDefaults.standard.set(rawValue, forKey: Self.storageKey)
    }

    var toggled: DesktopPointerMode {
        self == .trackpad ? .directTouch : .trackpad
    }
}

struct DesktopViewportState: Equatable, Sendable {
    static let minScale: CGFloat = 1.0
    static let maxScale: CGFloat = 6.0
    static let snapThreshold: CGFloat = 1.03

    var scale: CGFloat = 1.0
    var offset: CGSize = .zero

    var isZoomed: Bool {
        scale > 1.01
    }

    var zoomPercentText: String {
        "\(Int((scale * 100).rounded()))%"
    }

    mutating func reset() {
        scale = Self.minScale
        offset = .zero
    }

    static func fittedContentSize(boxSize: CGSize, imageSize: CGSize?) -> CGSize {
        guard boxSize.width > 0, boxSize.height > 0 else { return .zero }
        guard let imageSize, imageSize.width > 0, imageSize.height > 0 else { return boxSize }
        let fitScale = min(boxSize.width / imageSize.width, boxSize.height / imageSize.height)
        return CGSize(width: imageSize.width * fitScale, height: imageSize.height * fitScale)
    }

    func clamped(boxSize: CGSize, imageSize: CGSize? = nil) -> DesktopViewportState {
        let s = min(max(scale, Self.minScale), Self.maxScale)
        if s <= 1.001 || boxSize.width <= 0 || boxSize.height <= 0 {
            return DesktopViewportState(scale: Self.minScale, offset: .zero)
        }
        let fitted = Self.fittedContentSize(boxSize: boxSize, imageSize: imageSize)
        let maxX = max(0, (fitted.width * s - boxSize.width) / 2.0)
        let maxY = max(0, (fitted.height * s - boxSize.height) / 2.0)
        let cx = min(max(offset.width, -maxX), maxX)
        let cy = min(max(offset.height, -maxY), maxY)
        return DesktopViewportState(scale: s, offset: CGSize(width: cx, height: cy))
    }

    func applyingZoom(factor: CGFloat, anchor: CGPoint, panDelta: CGSize, boxSize: CGSize, imageSize: CGSize? = nil) -> DesktopViewportState {
        guard factor.isFinite, factor > 0, boxSize.width > 0, boxSize.height > 0 else {
            return clamped(boxSize: boxSize, imageSize: imageSize)
        }
        let oldScale = max(Self.minScale, scale)
        let nextScale = min(max(oldScale * factor, Self.minScale), Self.maxScale)
        if nextScale <= 1.001 {
            return DesktopViewportState(scale: Self.minScale, offset: .zero)
        }
        let centerX = boxSize.width / 2.0
        let centerY = boxSize.height / 2.0
        let contentX = centerX + (anchor.x - centerX - offset.width) / oldScale
        let contentY = centerY + (anchor.y - centerY - offset.height) / oldScale
        let newAnchorX = anchor.x + panDelta.width
        let newAnchorY = anchor.y + panDelta.height
        let nextOffX = newAnchorX - centerX - (contentX - centerX) * nextScale
        let nextOffY = newAnchorY - centerY - (contentY - centerY) * nextScale
        return DesktopViewportState(
            scale: nextScale,
            offset: CGSize(width: nextOffX, height: nextOffY)
        ).clamped(boxSize: boxSize, imageSize: imageSize)
    }

    func applyingPan(delta: CGSize, boxSize: CGSize, imageSize: CGSize? = nil) -> DesktopViewportState {
        guard isZoomed else { return DesktopViewportState() }
        return DesktopViewportState(
            scale: scale,
            offset: CGSize(width: offset.width + delta.width, height: offset.height + delta.height)
        ).clamped(boxSize: boxSize, imageSize: imageSize)
    }

    func snappedAfterGesture(boxSize: CGSize, imageSize: CGSize? = nil) -> DesktopViewportState {
        if scale < Self.snapThreshold {
            return DesktopViewportState()
        }
        return clamped(boxSize: boxSize, imageSize: imageSize)
    }

    func viewportToContent(_ point: CGPoint, boxSize: CGSize) -> CGPoint {
        guard isZoomed, boxSize.width > 0, boxSize.height > 0 else { return point }
        let cx = boxSize.width / 2.0
        let cy = boxSize.height / 2.0
        return CGPoint(
            x: cx + (point.x - cx - offset.width) / scale,
            y: cy + (point.y - cy - offset.height) / scale
        )
    }

    func contentToViewport(_ point: CGPoint, boxSize: CGSize) -> CGPoint {
        guard isZoomed, boxSize.width > 0, boxSize.height > 0 else { return point }
        let cx = boxSize.width / 2.0
        let cy = boxSize.height / 2.0
        return CGPoint(
            x: cx + (point.x - cx) * scale + offset.width,
            y: cy + (point.y - cy) * scale + offset.height
        )
    }

    func ensuringVisible(screenPoint: CGPoint, boxSize: CGSize, imageSize: CGSize? = nil, margin: CGFloat? = nil) -> DesktopViewportState {
        guard isZoomed, boxSize.width > 0, boxSize.height > 0 else { return self }
        let pad = margin ?? min(48, min(boxSize.width, boxSize.height) * 0.12)
        var dx: CGFloat = 0
        var dy: CGFloat = 0
        if screenPoint.x < pad {
            dx = pad - screenPoint.x
        } else if screenPoint.x > boxSize.width - pad {
            dx = (boxSize.width - pad) - screenPoint.x
        }
        if screenPoint.y < pad {
            dy = pad - screenPoint.y
        } else if screenPoint.y > boxSize.height - pad {
            dy = (boxSize.height - pad) - screenPoint.y
        }
        if dx == 0 && dy == 0 {
            return self
        }
        return applyingPan(delta: CGSize(width: dx, height: dy), boxSize: boxSize, imageSize: imageSize)
    }
}

enum DesktopTwoFingerGestureKind: Equatable, Sendable {
    case pending
    case pinch
    case scroll
}

enum DesktopTwoFingerGesture {
    static let pinchThreshold: CGFloat = 14
    static let scrollThreshold: CGFloat = 10
    static let rightClickMaxDuration: TimeInterval = 0.40
    static let wheelScaleFactor: Double = 1.8
    static let maxWheelDelta: Double = 120

    static func classify(
        distChange: CGFloat,
        panTotal: CGFloat,
        pinchThreshold: CGFloat = Self.pinchThreshold,
        scrollThreshold: CGFloat = Self.scrollThreshold
    ) -> DesktopTwoFingerGestureKind {
        if distChange >= pinchThreshold && distChange > panTotal * 0.75 {
            return .pinch
        }
        if panTotal >= scrollThreshold {
            return .scroll
        }
        return .pending
    }

    static func isRightClickTap(duration: TimeInterval) -> Bool {
        duration >= 0 && duration <= rightClickMaxDuration
    }

    static func wheelDelta(
        panDx: CGFloat,
        panDy: CGFloat,
        scaleFactor: Double = Self.wheelScaleFactor,
        maxAbs: Double = Self.maxWheelDelta
    ) -> (dx: Double, dy: Double) {
        let dx = min(max(-Double(panDx) * scaleFactor, -maxAbs), maxAbs)
        let dy = min(max(-Double(panDy) * scaleFactor, -maxAbs), maxAbs)
        return (dx, dy)
    }
}

enum DesktopSingleFingerMoveAction: Equatable, Sendable {
    case viewportPan
    case mouseDrag
    case ignore
}

enum DesktopSingleFingerGesture {
    static let longPressDragDelay: TimeInterval = 0.40

    static func classifyDirectMove(
        isZoomed: Bool,
        readOnly: Bool,
        longPressDragActive: Bool
    ) -> DesktopSingleFingerMoveAction {
        if longPressDragActive {
            return readOnly ? .ignore : .mouseDrag
        }
        if isZoomed {
            return .viewportPan
        }
        return readOnly ? .ignore : .mouseDrag
    }
}

enum DesktopTelemetryFormat {
    static func fpsText(_ fps: Int, live: Bool) -> String {
        guard live else { return "—" }
        return "\(max(0, fps)) fps"
    }

    static func bitrateText(kbps: Int, live: Bool) -> String {
        guard live else { return "—" }
        let clamped = max(0, kbps)
        if clamped >= 1000 {
            let mbps = Double(clamped) / 1000.0
            return String(format: "%.1f Mbps", mbps)
        }
        return "\(clamped) kbps"
    }
}

struct DesktopVirtualCursorState: Equatable, Sendable {
    var nx: Double = 0.5
    var ny: Double = 0.5
    var dragging: Bool = false

    mutating func sync(nx: Double, ny: Double) {
        self.nx = min(max(nx, 0), 1)
        self.ny = min(max(ny, 0), 1)
    }

    mutating func applyDelta(
        dx: CGFloat,
        dy: CGFloat,
        contentSize: CGSize,
        viewportScale: CGFloat
    ) -> (nx: Double, ny: Double) {
        let w = max(Double(contentSize.width), 120)
        let h = max(Double(contentSize.height), 120)
        let speed = hypot(Double(dx), Double(dy))
        let gain: Double
        if speed < 3.0 {
            gain = 0.85
        } else if speed < 14.0 {
            gain = 1.25
        } else {
            gain = 1.85
        }
        let zoomDamping = max(1.0, Double(viewportScale))
        nx = min(max(nx + (Double(dx) * gain) / (w * zoomDamping), 0), 1)
        ny = min(max(ny + (Double(dy) * gain) / (h * zoomDamping), 0), 1)
        return (nx, ny)
    }

    func screenPoint(in boxSize: CGSize, imageSize: CGSize, viewport: DesktopViewportState) -> CGPoint? {
        guard boxSize.width > 0, boxSize.height > 0, imageSize.width > 0, imageSize.height > 0 else {
            return nil
        }
        let fitScale = min(boxSize.width / imageSize.width, boxSize.height / imageSize.height)
        let dw = imageSize.width * fitScale
        let dh = imageSize.height * fitScale
        let contentPt = CGPoint(
            x: (boxSize.width - dw) / 2.0 + CGFloat(nx) * dw,
            y: (boxSize.height - dh) / 2.0 + CGFloat(ny) * dh
        )
        return viewport.contentToViewport(contentPt, boxSize: boxSize)
    }
}

struct DesktopStickyModifiers: Equatable, Sendable {
    var ctrl: Bool = false
    var alt: Bool = false
    var meta: Bool = false
    var shift: Bool = false

    var hasAny: Bool {
        ctrl || alt || meta || shift
    }

    mutating func reset() {
        ctrl = false
        alt = false
        meta = false
        shift = false
    }

    func applied(to event: [String: Any]) -> [String: Any] {
        var out = event
        if ctrl { out["ctrl"] = true }
        if alt { out["alt"] = true }
        if meta { out["meta"] = true }
        if shift { out["shift"] = true }
        return out
    }

    static func shortcutKeyFromTypedDelta(oldText: String, newText: String) -> (key: String, code: String)? {
        guard newText.count == oldText.count + 1,
              newText.hasPrefix(oldText),
              let last = newText.last else {
            return nil
        }
        let lower = String(last).lowercased()
        guard lower.count == 1, let scalar = lower.unicodeScalars.first else {
            return nil
        }
        let v = scalar.value
        if v >= 97 && v <= 122 {
            return (lower, "Key\(lower.uppercased())")
        }
        if v >= 48 && v <= 57 {
            return (lower, "Digit\(lower)")
        }
        return nil
    }
}

struct DesktopDoubleTapTracker: Sendable {
    static let maxInterval: TimeInterval = 0.32
    static let maxDistance: CGFloat = 28

    private var lastTime: TimeInterval = -10
    private var lastPoint: CGPoint = .zero

    mutating func recordTap(at point: CGPoint, now: TimeInterval) -> Int {
        let dt = now - lastTime
        let dist = hypot(point.x - lastPoint.x, point.y - lastPoint.y)
        if dt >= 0 && dt <= Self.maxInterval && dist <= Self.maxDistance {
            lastTime = -10
            return 2
        }
        lastTime = now
        lastPoint = point
        return 1
    }

    mutating func reset() {
        lastTime = -10
    }
}

struct DesktopTapRipple: Equatable, Identifiable {
    let id = UUID()
    let point: CGPoint
    let isRightClick: Bool
}

struct DesktopVirtualCursorOverlay: View {
    @Environment(\.palette) private var p

    let point: CGPoint
    let dragging: Bool

    var body: some View {
        ZStack {
            if dragging {
                Circle()
                    .fill(p.accent.opacity(0.32))
                    .frame(width: 28, height: 28)
            }
            Image(systemName: "cursorarrow")
                .font(AppFont.font(.body, weight: .bold))
                .foregroundStyle(p.stageText)
                .shadow(color: p.stage.opacity(0.92), radius: 2, x: 0, y: 1)
                .offset(x: 6, y: 8)
        }
        .position(point)
        .allowsHitTesting(false)
        .accessibilityHidden(true)
    }
}

struct DesktopTapRippleOverlay: View {
    @Environment(\.palette) private var p

    let ripple: DesktopTapRipple
    @State private var expanded = false

    var body: some View {
        Circle()
            .strokeBorder(ripple.isRightClick ? p.busy : p.stageText, lineWidth: ripple.isRightClick ? 2.5 : 2)
            .background(
                Circle().fill((ripple.isRightClick ? p.busy : p.stageText).opacity(0.18))
            )
            .frame(width: expanded ? 42 : 14, height: expanded ? 42 : 14)
            .opacity(expanded ? 0 : 0.95)
            .position(ripple.point)
            .allowsHitTesting(false)
            .accessibilityHidden(true)
            .onAppear {
                withAnimation(.easeOut(duration: 0.28)) {
                    expanded = true
                }
            }
    }
}

struct DesktopTouchShortcutBar: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    let remotePlatform: String
    @Binding var modifiers: DesktopStickyModifiers
    let onSendKey: (_ key: String, _ code: String) -> Void
    let onSendCombo: (_ key: String, _ code: String, _ ctrl: Bool, _ meta: Bool) -> Void
    let onPasteClipboard: () -> Void

    private var isRemoteMac: Bool {
        remotePlatform.lowercased().contains("darwin")
    }

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 6) {
                modChip(label: isRemoteMac ? "⌃" : "Ctrl", a11y: "Control", active: $modifiers.ctrl)
                modChip(label: isRemoteMac ? "⌥" : "Alt", a11y: isRemoteMac ? "Option" : "Alt", active: $modifiers.alt)
                modChip(label: isRemoteMac ? "⌘" : "Win", a11y: isRemoteMac ? "Command" : "Meta", active: $modifiers.meta)
                modChip(label: "⇧", a11y: "Shift", active: $modifiers.shift)

                keyChip(label: "Esc", a11y: "Escape") { onSendKey("Escape", "Escape") }
                keyChip(label: "Tab", a11y: "Tab") { onSendKey("Tab", "Tab") }
                keyChip(label: "←", a11y: "Arrow Left") { onSendKey("ArrowLeft", "ArrowLeft") }
                keyChip(label: "↑", a11y: "Arrow Up") { onSendKey("ArrowUp", "ArrowUp") }
                keyChip(label: "↓", a11y: "Arrow Down") { onSendKey("ArrowDown", "ArrowDown") }
                keyChip(label: "→", a11y: "Arrow Right") { onSendKey("ArrowRight", "ArrowRight") }
                keyChip(label: "Del", a11y: "Delete") { onSendKey("Delete", "Delete") }
                keyChip(label: "Home", a11y: "Home") { onSendKey("Home", "Home") }
                keyChip(label: "End", a11y: "End") { onSendKey("End", "End") }

                iconKeyChip(systemImage: "doc.on.clipboard", label: hub.t("pasteClipboard")) {
                    onPasteClipboard()
                }
                keyChip(label: isRemoteMac ? "⌘C" : "Ctrl+C", a11y: hub.t("copy")) {
                    onSendCombo("c", "KeyC", !isRemoteMac, isRemoteMac)
                }
                keyChip(label: isRemoteMac ? "⌘V" : "Ctrl+V", a11y: hub.t("pasteClipboard")) {
                    onSendCombo("v", "KeyV", !isRemoteMac, isRemoteMac)
                }
                keyChip(label: isRemoteMac ? "⌘Z" : "Ctrl+Z", a11y: "Undo") {
                    onSendCombo("z", "KeyZ", !isRemoteMac, isRemoteMac)
                }
            }
            .padding(.horizontal, 2)
        }
        .environment(\.colorScheme, .dark)
        .environment(\.palette, Palette(dark: true))
    }

    private func modChip(label: String, a11y: String, active: Binding<Bool>) -> some View {
        Button {
            platformTriggerDesktopHaptic(.selection)
            active.wrappedValue.toggle()
        } label: {
            Text(label)
                .font(AppFont.font(.caption, weight: .semibold))
                .foregroundStyle(active.wrappedValue ? p.stage : p.stageText)
                .padding(.horizontal, 10)
                .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                .background(
                    RoundedRectangle(cornerRadius: 10, style: .continuous)
                        .fill(active.wrappedValue ? p.stageText : p.stagePill)
                )
                .contentShape(Rectangle())
        }
        .buttonStyle(.borderless)
        .accessibilityLabel(a11y)
        .help(a11y)
    }

    private func keyChip(label: String, a11y: String, action: @escaping () -> Void) -> some View {
        Button {
            platformTriggerDesktopHaptic(.tap)
            action()
        } label: {
            Text(label)
                .font(AppFont.font(.caption, weight: .medium))
                .foregroundStyle(p.stageText)
                .padding(.horizontal, 10)
                .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                .background(
                    RoundedRectangle(cornerRadius: 10, style: .continuous)
                        .fill(p.stagePill)
                )
                .contentShape(Rectangle())
        }
        .buttonStyle(.borderless)
        .accessibilityLabel(a11y)
        .help(a11y)
    }

    private func iconKeyChip(systemImage: String, label: String, action: @escaping () -> Void) -> some View {
        Button {
            platformTriggerDesktopHaptic(.tap)
            action()
        } label: {
            HStack(spacing: 4) {
                Image(systemName: systemImage)
                    .font(AppFont.font(.caption, weight: .semibold))
                Text(label)
                    .font(AppFont.font(.caption, weight: .medium))
                    .lineLimit(1)
            }
            .foregroundStyle(p.stageText)
            .padding(.horizontal, 10)
            .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
            .background(
                RoundedRectangle(cornerRadius: 10, style: .continuous)
                    .fill(p.stagePill)
            )
            .contentShape(Rectangle())
        }
        .buttonStyle(.borderless)
        .accessibilityLabel(label)
        .help(label)
    }
}
