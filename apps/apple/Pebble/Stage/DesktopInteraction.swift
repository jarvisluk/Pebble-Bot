import SwiftUI
enum DesktopPointerMode: String, CaseIterable, Sendable {
    case directTouch = "direct"; case trackpad = "trackpad"; private static let storageKey = "pebble.desktopPointerMode"; static func loadPersisted() -> DesktopPointerMode { guard let raw = UserDefaults.standard.string(forKey: storageKey), let mode = DesktopPointerMode(rawValue: raw) else { return .directTouch }; return mode }; func persist() { UserDefaults.standard.set(rawValue, forKey: Self.storageKey) }; var toggled: DesktopPointerMode { self == .trackpad ? .directTouch : .trackpad }
}
public struct DesktopViewportState: Equatable, Sendable {
    public static let minScale: CGFloat = 1.0
    public static let maxScale: CGFloat = 6.0
    static let snapThreshold: CGFloat = 1.03

    public var scale: CGFloat = 1.0
    public var offset: CGSize = .zero

    public init(scale: CGFloat = 1.0, offset: CGSize = .zero) {
        self.scale = Self.clampScale(scale)
        self.offset = offset
    }

    public var isZoomed: Bool { scale > 1.01 }
    public var isPanned: Bool { abs(offset.width) > 0.5 || abs(offset.height) > 0.5 }
    public var isTransformed: Bool { isZoomed || isPanned }
    var zoomPercentText: String { "\(Int((scale * 100).rounded()))%" }

    public static func clampScale(_ raw: CGFloat) -> CGFloat {
        min(max(raw, minScale), maxScale)
    }

    public static func clampedOffset(
        _ raw: CGSize,
        scale: CGFloat,
        contentSize: CGSize,
        containerSize: CGSize,
        bottomInset: CGFloat = 0
    ) -> CGSize {
        guard contentSize.width > 0, contentSize.height > 0,
              containerSize.width > 0, containerSize.height > 0 else {
            return .zero
        }
        let s = clampScale(scale)
        let minVisibleX = min(72.0, containerSize.width * 0.22)
        let minVisibleY = min(72.0, containerSize.height * 0.18)
        let maxX = max(0, (contentSize.width * s + containerSize.width) / 2.0 - minVisibleX)
        let maxDownY = max(0, (contentSize.height * s + containerSize.height) / 2.0 - minVisibleY)
        let maxUpY = maxDownY + max(0, bottomInset)
        return CGSize(
            width: min(max(raw.width, -maxX), maxX),
            height: min(max(raw.height, -maxUpY), maxDownY)
        )
    }

    public static func clampedOffset(_ raw: CGSize, scale: CGFloat, contentSize: CGSize) -> CGSize {
        clampedOffset(raw, scale: scale, contentSize: contentSize, containerSize: contentSize)
    }

    public static func aspectFitRect(containerSize: CGSize, aspect: CGFloat) -> CGRect {
        guard containerSize.width > 0, containerSize.height > 0, aspect > 0 else { return .zero }
        let containerAspect = containerSize.width / containerSize.height
        if containerAspect > aspect {
            let h = containerSize.height
            let w = h * aspect
            return CGRect(x: (containerSize.width - w) / 2.0, y: 0, width: w, height: h)
        } else {
            let w = containerSize.width
            let h = w / aspect
            return CGRect(x: 0, y: (containerSize.height - h) / 2.0, width: w, height: h)
        }
    }

    public mutating func reset() {
        scale = Self.minScale
        offset = .zero
    }

    public mutating func applyZoom(
        newScale rawScale: CGFloat,
        anchorInContainer anchor: CGPoint,
        containerSize: CGSize,
        contentRect: CGRect,
        bottomInset: CGFloat = 0
    ) {
        let clamped = Self.clampScale(rawScale)
        guard abs(clamped - scale) > 0.0001 else { return }
        let center = CGPoint(x: containerSize.width / 2.0, y: containerSize.height / 2.0)
        let relX = anchor.x - center.x - offset.width
        let relY = anchor.y - center.y - offset.height
        let ratio = clamped / max(scale, 0.001)
        let nextOffset = CGSize(
            width: offset.width - relX * (ratio - 1.0),
            height: offset.height - relY * (ratio - 1.0)
        )
        scale = clamped
        offset = Self.clampedOffset(
            nextOffset,
            scale: clamped,
            contentSize: contentRect.size,
            containerSize: containerSize,
            bottomInset: bottomInset
        )
    }

    public mutating func applyPan(delta: CGSize, contentSize: CGSize, containerSize: CGSize? = nil, bottomInset: CGFloat = 0) {
        let proposed = CGSize(width: offset.width + delta.width, height: offset.height + delta.height)
        offset = Self.clampedOffset(
            proposed,
            scale: scale,
            contentSize: contentSize,
            containerSize: containerSize ?? contentSize,
            bottomInset: bottomInset
        )
    }

    static func fittedContentSize(boxSize: CGSize, imageSize: CGSize?) -> CGSize {
        guard boxSize.width > 0, boxSize.height > 0 else { return .zero }
        guard let imageSize, imageSize.width > 0, imageSize.height > 0 else { return boxSize }
        return DesktopLetterboxCoordinateMapper.fittedVideoRect(
            in: boxSize,
            aspect: imageSize.width / imageSize.height
        ).size
    }

    func clamped(boxSize: CGSize, imageSize: CGSize? = nil, bottomInset: CGFloat = 0) -> DesktopViewportState {
        let s = DesktopAnchoredZoomHelper.clampedScale(scale)
        if boxSize.width <= 0 || boxSize.height <= 0 {
            return DesktopViewportState(scale: Self.minScale, offset: .zero)
        }
        let fitted = Self.fittedContentSize(boxSize: boxSize, imageSize: imageSize)
        let clampedOff = Self.clampedOffset(
            offset,
            scale: s,
            contentSize: fitted,
            containerSize: boxSize,
            bottomInset: bottomInset
        )
        return DesktopViewportState(scale: s, offset: clampedOff)
    }

    func applyingZoom(factor: CGFloat, anchor: CGPoint, panDelta: CGSize, boxSize: CGSize, imageSize: CGSize? = nil, bottomInset: CGFloat = 0) -> DesktopViewportState {
        guard factor.isFinite, factor > 0, boxSize.width > 0, boxSize.height > 0 else {
            return clamped(boxSize: boxSize, imageSize: imageSize, bottomInset: bottomInset)
        }
        let oldScale = max(Self.minScale, scale)
        let nextScale = DesktopAnchoredZoomHelper.clampedScale(oldScale * factor)
        let centerX = boxSize.width / 2.0
        let centerY = boxSize.height / 2.0
        let contentX = centerX + (anchor.x - centerX - offset.width) / oldScale
        let contentY = centerY + (anchor.y - centerY - offset.height) / oldScale
        let newAnchorX = anchor.x + panDelta.width
        let newAnchorY = anchor.y + panDelta.height
        let nextOffX = newAnchorX - centerX - (contentX - centerX) * nextScale
        let nextOffY = newAnchorY - centerY - (contentY - centerY) * nextScale
        return DesktopViewportState(scale: nextScale, offset: CGSize(width: nextOffX, height: nextOffY))
            .clamped(boxSize: boxSize, imageSize: imageSize, bottomInset: bottomInset)
    }
    func applyingPan(delta: CGSize, boxSize: CGSize, imageSize: CGSize? = nil, bottomInset: CGFloat = 0) -> DesktopViewportState { return DesktopViewportState(scale: scale, offset: CGSize(width: offset.width + delta.width, height: offset.height + delta.height)).clamped(boxSize: boxSize, imageSize: imageSize, bottomInset: bottomInset) }; func snappedAfterGesture(boxSize: CGSize, imageSize: CGSize? = nil, bottomInset: CGFloat = 0) -> DesktopViewportState { let s = scale < Self.snapThreshold ? Self.minScale : scale; return DesktopViewportState(scale: s, offset: offset).clamped(boxSize: boxSize, imageSize: imageSize, bottomInset: bottomInset) }; func viewportToContent(_ point: CGPoint, boxSize: CGSize) -> CGPoint { guard isTransformed, boxSize.width > 0, boxSize.height > 0 else { return point }; let cx = boxSize.width / 2.0; let cy = boxSize.height / 2.0; return CGPoint(x: cx + (point.x - cx - offset.width) / scale, y: cy + (point.y - cy - offset.height) / scale) }
    func contentToViewport(_ point: CGPoint, boxSize: CGSize) -> CGPoint { guard isTransformed, boxSize.width > 0, boxSize.height > 0 else { return point }; let cx = boxSize.width / 2.0; let cy = boxSize.height / 2.0; return CGPoint(x: cx + (point.x - cx) * scale + offset.width, y: cy + (point.y - cy) * scale + offset.height) }; func ensuringVisible(screenPoint: CGPoint, boxSize: CGSize, imageSize: CGSize? = nil, margin: CGFloat? = nil) -> DesktopViewportState { guard isTransformed, boxSize.width > 0, boxSize.height > 0 else { return self }; let pad = margin ?? min(48, min(boxSize.width, boxSize.height) * 0.12); var dx: CGFloat = 0; var dy: CGFloat = 0; if screenPoint.x < pad { dx = pad - screenPoint.x } else if screenPoint.x > boxSize.width - pad { dx = (boxSize.width - pad) - screenPoint.x }; if screenPoint.y < pad { dy = pad - screenPoint.y } else if screenPoint.y > boxSize.height - pad { dy = (boxSize.height - pad) - screenPoint.y }; if dx == 0 && dy == 0 { return self }; return applyingPan(delta: CGSize(width: dx, height: dy), boxSize: boxSize, imageSize: imageSize) }
    static func actualSizeScale(boxSize: CGSize, imageSize: CGSize?) -> CGFloat {
        guard let imageSize, imageSize.width > 0, imageSize.height > 0, boxSize.width > 0, boxSize.height > 0 else { return Self.minScale }
        let fitted = fittedContentSize(boxSize: boxSize, imageSize: imageSize)
        guard fitted.width > 0, fitted.height > 0 else { return Self.minScale }
        let ratio = max(imageSize.width / fitted.width, imageSize.height / fitted.height)
        return min(max(ratio, Self.minScale), Self.maxScale)
    }
    func settingScale(_ targetScale: CGFloat, boxSize: CGSize, imageSize: CGSize? = nil) -> DesktopViewportState {
        let clampedScale = min(max(targetScale, Self.minScale), Self.maxScale)
        if clampedScale <= 1.001 { return DesktopViewportState() }
        let anchor = CGPoint(x: boxSize.width / 2.0, y: boxSize.height / 2.0)
        return applyingZoom(factor: clampedScale / max(Self.minScale, scale), anchor: anchor, panDelta: .zero, boxSize: boxSize, imageSize: imageSize)
    }
    func applyingEdgePan(pointer: CGPoint, boxSize: CGSize, imageSize: CGSize? = nil, edgeMargin: CGFloat = 48, maxStep: CGFloat = 18) -> DesktopViewportState {
        guard isTransformed, boxSize.width > 0, boxSize.height > 0, edgeMargin > 0, maxStep > 0 else { return self }
        let margin = min(edgeMargin, min(boxSize.width, boxSize.height) * 0.25)
        guard margin > 0 else { return self }
        var dx: CGFloat = 0
        var dy: CGFloat = 0
        if pointer.x < margin {
            let t = min(max((margin - pointer.x) / margin, 0), 1)
            dx = maxStep * t
        } else if pointer.x > boxSize.width - margin {
            let t = min(max((pointer.x - (boxSize.width - margin)) / margin, 0), 1)
            dx = -maxStep * t
        }
        if pointer.y < margin {
            let t = min(max((margin - pointer.y) / margin, 0), 1)
            dy = maxStep * t
        } else if pointer.y > boxSize.height - margin {
            let t = min(max((pointer.y - (boxSize.height - margin)) / margin, 0), 1)
            dy = -maxStep * t
        }
        guard dx != 0 || dy != 0 else { return self }
        return applyingPan(delta: CGSize(width: dx, height: dy), boxSize: boxSize, imageSize: imageSize)
    }
}
enum DesktopTwoFingerGestureKind: Equatable, Sendable { case pending; case pinch; case scroll }
enum DesktopTwoFingerGesture {
    static let pinchThreshold: CGFloat = 14; static let scrollThreshold: CGFloat = 10; static let rightClickMaxDuration: TimeInterval = 0.40; static let wheelScaleFactor: Double = 1.8; static let maxWheelDelta: Double = 120; static func classify(distChange: CGFloat, panTotal: CGFloat, pinchThreshold: CGFloat = Self.pinchThreshold, scrollThreshold: CGFloat = Self.scrollThreshold) -> DesktopTwoFingerGestureKind { if distChange >= pinchThreshold && distChange > panTotal * 0.75 { return .pinch }; if panTotal >= scrollThreshold { return .scroll }; return .pending }; static func isRightClickTap(duration: TimeInterval) -> Bool { duration >= 0 && duration <= rightClickMaxDuration }; static func wheelDelta(panDx: CGFloat, panDy: CGFloat, scaleFactor: Double = Self.wheelScaleFactor, maxAbs: Double = Self.maxWheelDelta) -> (dx: Double, dy: Double) { let dx = min(max(-Double(panDx) * scaleFactor, -maxAbs), maxAbs); let dy = min(max(-Double(panDy) * scaleFactor, -maxAbs), maxAbs); return (dx, dy) }
}
enum DesktopSingleFingerMoveAction: Equatable, Sendable { case viewportPan; case mouseDrag; case ignore }
enum DesktopTouchLongPressReleaseAction: Equatable, Sendable { case rightClick; case endDrag; case ignore }
enum DesktopSingleFingerGesture {
    static let longPressDragDelay: TimeInterval = 0.40
    static func longPressMoveThreshold(pointerMode: DesktopPointerMode) -> CGFloat {
        pointerMode == .trackpad ? 4.0 : 6.0
    }
    static func classifyLongPressRelease(readOnly: Bool, didMove: Bool) -> DesktopTouchLongPressReleaseAction {
        if readOnly { return .ignore }
        return didMove ? .endDrag : .rightClick
    }
    static func classifyDirectMove(isZoomed: Bool, readOnly: Bool, longPressDragActive: Bool, armDrag: Bool = false) -> DesktopSingleFingerMoveAction {
        if longPressDragActive || armDrag { return readOnly ? .ignore : .mouseDrag }
        return .viewportPan
    }
}
public enum DesktopQualityPreset: String, CaseIterable, Identifiable, Sendable {
    case auto = "auto"
    case low = "low"
    case medium = "medium"
    case high = "high"
    case ultra = "ultra"
    public var id: String { rawValue }
    var i18nKey: String {
        switch self {
        case .auto: return "deskPresetAuto"
        case .low: return "deskPresetLow"
        case .medium: return "deskPresetMedium"
        case .high: return "deskPresetHigh"
        case .ultra: return "deskPresetUltra"
        }
    }
}
enum DesktopTelemetryFormat {
    static func fpsText(_ fps: Int, live: Bool) -> String { guard live else { return "—" }; return "\(max(0, fps)) fps" }; static func bitrateText(kbps: Int, live: Bool) -> String { guard live else { return "—" }; let clamped = max(0, kbps); if clamped >= 1000 { let mbps = Double(clamped) / 1000.0; return "\(formatFixed1(mbps)) Mbps" }; return "\(clamped) kbps" }
    static func rttText(_ rttMs: Int?, live: Bool) -> String { guard live, let rttMs, rttMs >= 0 else { return "—" }; return "\(rttMs) ms" }
}
struct DesktopVirtualCursorState: Equatable, Sendable {
    var nx: Double = 0.5; var ny: Double = 0.5; var dragging: Bool = false; mutating func sync(nx: Double, ny: Double) { self.nx = min(max(nx, 0), 1); self.ny = min(max(ny, 0), 1) }; mutating func applyDelta(dx: CGFloat, dy: CGFloat, boxSize: CGSize, imageSize: CGSize? = nil, viewportScale: CGFloat, dt: TimeInterval? = nil) -> (nx: Double, ny: Double) { let fitted = DesktopViewportState.fittedContentSize(boxSize: boxSize, imageSize: imageSize); let next = DesktopTrackpadCursorMath.step(nx: nx, ny: ny, dx: Double(dx), dy: Double(dy), contentWidth: Double(fitted.width), contentHeight: Double(fitted.height), viewportScale: Double(viewportScale), dt: dt); nx = next.nx; ny = next.ny; return (nx, ny) }; func screenPoint(in boxSize: CGSize, imageSize: CGSize, viewport: DesktopViewportState) -> CGPoint? { guard boxSize.width > 0, boxSize.height > 0, imageSize.width > 0, imageSize.height > 0 else { return nil }; return DesktopLetterboxCoordinateMapper.normalizedToViewport(normalizedPoint: CGPoint(x: nx, y: ny), containerSize: boxSize, remoteAspect: imageSize.width / imageSize.height, viewport: viewport) }
}
struct DesktopStickyModifiers: Equatable, Sendable {
    var ctrl: Bool = false; var alt: Bool = false; var meta: Bool = false; var shift: Bool = false; var hasAny: Bool { ctrl || alt || meta || shift }; mutating func reset() { ctrl = false; alt = false; meta = false; shift = false }; func applied(to event: [String: Any]) -> [String: Any] { var out = event; if ctrl { out["ctrl"] = true }; if alt { out["alt"] = true }; if meta { out["meta"] = true }; if shift { out["shift"] = true }; return out }; static func shortcutKeyFromTypedDelta(oldText: String, newText: String) -> (key: String, code: String)? { guard newText.count == oldText.count + 1, newText.hasPrefix(oldText), let last = newText.last else { return nil }; let lower = String(last).lowercased(); guard lower.count == 1, let scalar = lower.unicodeScalars.first else { return nil }; let v = scalar.value; if v >= 97 && v <= 122 { return (lower, "Key\(lower.uppercased())") }; if v >= 48 && v <= 57 { return (lower, "Digit\(lower)") }; return nil }
}
struct DesktopDoubleTapTracker: Sendable {
    static let maxInterval: TimeInterval = 0.32
    static let maxDistance: CGFloat = 28
    static let maxClickCount: Int = 3
    private var lastTime: TimeInterval = -10
    private var lastPoint: CGPoint = .zero
    private var clickCount: Int = 0
    mutating func recordTap(at point: CGPoint, now: TimeInterval) -> Int {
        let dt = now - lastTime
        let dist = hypot(point.x - lastPoint.x, point.y - lastPoint.y)
        if dt >= 0 && dt <= Self.maxInterval && dist <= Self.maxDistance && clickCount > 0 && clickCount < Self.maxClickCount {
            clickCount += 1
        } else {
            clickCount = 1
        }
        lastTime = now
        lastPoint = point
        let result = clickCount
        if clickCount >= Self.maxClickCount {
            clickCount = 0
            lastTime = -10
        }
        return result
    }
    mutating func reset() {
        lastTime = -10
        clickCount = 0
    }
    static func clickKind(for clickCount: Int) -> String {
        clickCount == 2 ? "double_click" : "click"
    }
}
struct DesktopTapRipple: Equatable, Identifiable { let id = UUID(); let point: CGPoint; let isRightClick: Bool }
struct DesktopVirtualCursorOverlay: View {
    @Environment(\.palette) private var p; let point: CGPoint; let dragging: Bool
    var body: some View {
        ZStack {
            if dragging { Circle().fill(p.accent.opacity(0.32)).frame(width: 28, height: 28) }
            Image(systemName: "cursorarrow").font(AppFont.font(.body, weight: .bold)).foregroundStyle(p.stageText).shadow(color: p.stage.opacity(0.92), radius: 2, x: 0, y: 1).offset(x: 6, y: 8)
        }.position(point).allowsHitTesting(false).accessibilityHidden(true)
    }
}
struct DesktopTapRippleOverlay: View {
    @Environment(\.palette) private var p; let ripple: DesktopTapRipple; @State private var expanded = false
    var body: some View {
        Circle().strokeBorder(ripple.isRightClick ? p.busy : p.stageText, lineWidth: ripple.isRightClick ? 2.5 : 2).background(Circle().fill((ripple.isRightClick ? p.busy : p.stageText).opacity(0.18))).frame(width: expanded ? 42 : 14, height: expanded ? 42 : 14).opacity(expanded ? 0 : 0.95).position(ripple.point).allowsHitTesting(false).accessibilityHidden(true).onAppear { withAnimation(.easeOut(duration: 0.28)) { expanded = true } }
    }
}
struct DesktopTouchShortcutBar: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    let remotePlatform: String
    @Binding var modifiers: DesktopStickyModifiers
    let onSendKey: (_ key: String, _ code: String) -> Void
    let onSendCombo: (_ key: String, _ code: String, _ ctrl: Bool, _ meta: Bool) -> Void
    let onSendPayload: (_ payload: [String: Any]) -> Void
    let onPasteClipboard: () -> Void
    let onTypeClipboard: () -> Void
    let onPullClipboard: () -> Void
    let onPushClipboard: () -> Void
    @State private var expanded = false
    private var isRemoteMac: Bool { DesktopShortcutMapper.isRemoteMac(remotePlatform) }
    var body: some View {
        VStack(spacing: 6) {
            if expanded {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 6) {
                        keyChip(label: "Home", a11y: "Home") { onSendKey("Home", "Home") }
                        keyChip(label: "End", a11y: "End") { onSendKey("End", "End") }
                        keyChip(label: "PgUp", a11y: "Page Up") { onSendKey("PageUp", "PageUp") }
                        keyChip(label: "PgDn", a11y: "Page Down") { onSendKey("PageDown", "PageDown") }
                        keyChip(label: "Del", a11y: "Delete") { onSendKey("Delete", "Delete") }
                        ForEach(1...12, id: \.self) { idx in
                            keyChip(label: "F\(idx)", a11y: "F\(idx)") { onSendKey("F\(idx)", "F\(idx)") }
                        }
                    }.padding(.horizontal, 2)
                }
            }
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 6) {
                    modChip(label: isRemoteMac ? "⌃" : "Ctrl", a11y: "Control", active: $modifiers.ctrl)
                    modChip(label: isRemoteMac ? "⌥" : "Opt", a11y: isRemoteMac ? "Option" : "Alt", active: $modifiers.alt)
                    modChip(label: isRemoteMac ? "⌘" : "Win", a11y: isRemoteMac ? "Command" : "Meta", active: $modifiers.meta)
                    modChip(label: "⇧", a11y: "Shift", active: $modifiers.shift)
                    keyChip(label: "Esc", a11y: "Escape") { onSendKey("Escape", "Escape") }
                    keyChip(label: "Tab", a11y: "Tab") { onSendKey("Tab", "Tab") }
                    keyChip(label: "←", a11y: "Arrow Left") { onSendKey("ArrowLeft", "ArrowLeft") }
                    keyChip(label: "↑", a11y: "Arrow Up") { onSendKey("ArrowUp", "ArrowUp") }
                    keyChip(label: "↓", a11y: "Arrow Down") { onSendKey("ArrowDown", "ArrowDown") }
                    keyChip(label: "→", a11y: "Arrow Right") { onSendKey("ArrowRight", "ArrowRight") }
                    Button {
                        platformTriggerDesktopHaptic(.selection)
                        withAnimation(.easeOut(duration: 0.16)) { expanded.toggle() }
                    } label: {
                        HStack(spacing: 4) {
                            Text("Fn")
                                .font(AppFont.font(.caption, weight: .semibold))
                            Image(systemName: expanded ? "chevron.down" : "chevron.up")
                                .font(AppFont.font(.caption, weight: .semibold))
                                .accessibilityHidden(true)
                        }
                        .foregroundStyle(expanded ? p.stage : p.stageText)
                        .padding(.horizontal, 10)
                        .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                        .background(RoundedRectangle(cornerRadius: 10, style: .continuous).fill(expanded ? p.stageText : p.stagePill))
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.borderless)
                    .accessibilityLabel(expanded ? hub.t("deskCollapseKeys") : hub.t("deskExpandKeys"))
                    .help(expanded ? hub.t("deskCollapseKeys") : hub.t("deskExpandKeys"))
                    iconKeyChip(systemImage: "keyboard.badge.ellipsis", label: hub.t("deskTypeClipboard")) { onTypeClipboard() }
                    Menu {
                        Button {
                            platformTriggerDesktopHaptic(.tap)
                            onSendPayload(isRemoteMac ? ["kind": "key", "key": "Tab", "code": "Tab", "meta": true] : ["kind": "key", "key": "Tab", "code": "Tab", "alt": true])
                        } label: { Label(hub.t("deskSwitchWindow"), systemImage: "macwindow.on.rectangle") }
                        Button {
                            platformTriggerDesktopHaptic(.tap)
                            onSendPayload(isRemoteMac ? ["kind": "key", "key": " ", "code": "Space", "meta": true] : ["kind": "key", "key": "Meta", "code": "MetaLeft"])
                        } label: { Label(hub.t("deskRemoteLauncher"), systemImage: "magnifyingglass") }
                        Button {
                            platformTriggerDesktopHaptic(.tap)
                            onSendPayload(["kind": "key", "key": "Delete", "code": "Delete", "ctrl": true, "alt": true])
                        } label: { Label("Ctrl+Alt+Del", systemImage: "exclamationmark.triangle") }
                        Button {
                            platformTriggerDesktopHaptic(.tap)
                            onSendPayload(isRemoteMac ? ["kind": "key", "key": "q", "code": "KeyQ", "ctrl": true, "meta": true] : ["kind": "key", "key": "l", "code": "KeyL", "meta": true])
                        } label: { Label(hub.t("deskLockScreen"), systemImage: "lock") }
                        Divider()
                        Button {
                            platformTriggerDesktopHaptic(.tap)
                            onSendCombo("a", "KeyA", !isRemoteMac, isRemoteMac)
                        } label: { Label(hub.t("deskSelectAll"), systemImage: "selection.pin.in.out") }
                        Button {
                            platformTriggerDesktopHaptic(.tap)
                            onSendCombo("x", "KeyX", !isRemoteMac, isRemoteMac)
                        } label: { Label(hub.t("deskCut"), systemImage: "scissors") }
                        Divider()
                        Button {
                            platformTriggerDesktopHaptic(.tap)
                            onPullClipboard()
                        } label: { Label(hub.t("deskClipboardPull"), systemImage: "arrow.down.doc") }
                        Button {
                            platformTriggerDesktopHaptic(.tap)
                            onPushClipboard()
                        } label: { Label(hub.t("deskClipboardPush"), systemImage: "arrow.up.doc") }
                    } label: {
                        HStack(spacing: 4) {
                            Image(systemName: "command").font(AppFont.font(.caption, weight: .semibold))
                            Text(hub.t("deskShortcuts")).font(AppFont.font(.caption, weight: .medium)).lineLimit(1).minimumScaleFactor(0.85)
                        }
                        .foregroundStyle(p.stageText)
                        .padding(.horizontal, 10)
                        .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                        .background(RoundedRectangle(cornerRadius: 10, style: .continuous).fill(p.stagePill))
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.borderless)
                    .menuIndicator(.hidden)
                    .accessibilityLabel(hub.t("deskShortcuts"))
                    .help(hub.t("deskShortcuts"))
                    iconKeyChip(systemImage: "doc.on.clipboard", label: hub.t("pasteClipboard")) { onPasteClipboard() }
                    keyChip(label: isRemoteMac ? "⌘C" : "Ctrl+C", a11y: hub.t("copy")) { onSendCombo("c", "KeyC", !isRemoteMac, isRemoteMac) }
                    keyChip(label: isRemoteMac ? "⌘V" : "Ctrl+V", a11y: hub.t("pasteClipboard")) { onSendCombo("v", "KeyV", !isRemoteMac, isRemoteMac) }
                    keyChip(label: isRemoteMac ? "⌘Z" : "Ctrl+Z", a11y: "Undo") { onSendCombo("z", "KeyZ", !isRemoteMac, isRemoteMac) }
                }.padding(.horizontal, 2)
            }
        }.environment(\.colorScheme, .dark).environment(\.palette, Palette.dark)
    }
    private func modChip(label: String, a11y: String, active: Binding<Bool>) -> some View { Button { platformTriggerDesktopHaptic(.selection); active.wrappedValue.toggle() } label: { Text(label).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(active.wrappedValue ? p.stage : p.stageText).padding(.horizontal, 10).frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget).background(RoundedRectangle(cornerRadius: 10, style: .continuous) .fill(active.wrappedValue ? p.stageText : p.stagePill)).contentShape(Rectangle()) }.buttonStyle(.borderless).accessibilityLabel(a11y).help(a11y) }; private func keyChip(label: String, a11y: String, action: @escaping () -> Void) -> some View { Button { platformTriggerDesktopHaptic(.tap); action() } label: { Text(label).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.stageText).padding(.horizontal, 10).frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget).background(RoundedRectangle(cornerRadius: 10, style: .continuous) .fill(p.stagePill)).contentShape(Rectangle()) }.buttonStyle(.borderless).accessibilityLabel(a11y).help(a11y) }
    private func iconKeyChip(systemImage: String, label: String, action: @escaping () -> Void) -> some View { Button { platformTriggerDesktopHaptic(.tap); action() } label: { HStack(spacing: 4) { Image(systemName: systemImage).font(AppFont.font(.caption, weight: .semibold)); Text(label).font(AppFont.font(.caption, weight: .medium)).lineLimit(1) }.foregroundStyle(p.stageText).padding(.horizontal, 10).frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget).background(RoundedRectangle(cornerRadius: 10, style: .continuous) .fill(p.stagePill)).contentShape(Rectangle()) }.buttonStyle(.borderless).accessibilityLabel(label).help(label) }
}
enum DesktopGestureMode: String, CaseIterable, Sendable {
    case localZoom = "local_zoom"
    case remoteGestures = "remote_gestures"

    /// Desktop trackpad platforms (macOS) map two-finger pinch directly to the
    /// remote host by default; touchscreen platforms (iOS/iPadOS) default to
    /// local viewport zoom so mobile users can inspect fine desktop UI details.
    static var platformDefault: DesktopGestureMode {
        platformIsTouch ? .localZoom : .remoteGestures
    }
}
enum DesktopGestureEventBuilder {
    static func systemAction(_ action: DesktopRemoteSystemAction) -> [String: Any] {
        [
            "kind": "gesture",
            "gesture": action.rawValue,
        ]
    }
    static func spaceLeft() -> [String: Any] { systemAction(.spaceLeft) }
    static func spaceRight() -> [String: Any] { systemAction(.spaceRight) }
    static func missionControl() -> [String: Any] { systemAction(.missionControl) }
    static func appExpose() -> [String: Any] { systemAction(.appExpose) }
    static func pinchFactor(fromMagnification magnification: Double) -> Double {
        guard magnification.isFinite else { return 1.0 }
        return min(max(1.0 + magnification, 0.1), 10.0)
    }
    static func phaseString(began: Bool, ended: Bool, cancelled: Bool) -> String {
        if cancelled { return "cancelled" }
        if ended { return "ended" }
        if began { return "began" }
        return "changed"
    }
    static func pinch(scale: Double, phase: String, nx: Double, ny: Double) -> [String: Any] {
        [
            "kind": "gesture",
            "gesture": "pinch",
            "scale": scale.isFinite ? max(0.1, min(scale, 10.0)) : 1.0,
            "phase": phase,
            "nx": min(max(nx, 0.0), 1.0),
            "ny": min(max(ny, 0.0), 1.0)
        ]
    }
    static func rotate(rotation: Double, phase: String, nx: Double, ny: Double) -> [String: Any] {
        [
            "kind": "gesture",
            "gesture": "rotate",
            "rotation": rotation.isFinite ? rotation : 0.0,
            "phase": phase,
            "nx": min(max(nx, 0.0), 1.0),
            "ny": min(max(ny, 0.0), 1.0)
        ]
    }
    static func swipe(direction: String, fingers: Int = 3) -> [String: Any] {
        [
            "kind": "gesture",
            "gesture": direction,
            "fingers": max(2, fingers)
        ]
    }
    static func classifySwipe(dx: Double, dy: Double, threshold: Double = 42.0) -> String? {
        let ax = abs(dx)
        let ay = abs(dy)
        guard max(ax, ay) >= threshold else { return nil }
        if ax >= ay {
            return dx < 0 ? "swipe_left" : "swipe_right"
        }
        return dy < 0 ? "mission_control" : "app_expose"
    }
}
struct DesktopStylusMetadata: Equatable, Sendable {
    var pointerType: String = "pen"
    var pressure: Double
    var tiltX: Double
    var tiltY: Double

    func applying(to payload: [String: Any]) -> [String: Any] {
        var out = payload
        out["pointerType"] = pointerType
        out["pressure"] = min(max(pressure, 0.0), 1.0)
        out["tiltX"] = min(max(tiltX, -90.0), 90.0)
        out["tiltY"] = min(max(tiltY, -90.0), 90.0)
        return out
    }

    static func fromApplePencil(force: CGFloat, maxForce: CGFloat, altitudeAngle: CGFloat, azimuthAngle: CGFloat) -> DesktopStylusMetadata {
        let normalizedForce: Double
        if maxForce > 0, force.isFinite, maxForce.isFinite {
            normalizedForce = min(max(Double(force / maxForce), 0.0), 1.0)
        } else {
            normalizedForce = 0.5
        }
        let clampedAlt = altitudeAngle.isFinite ? min(max(Double(altitudeAngle), 0.0), Double.pi / 2.0) : (Double.pi / 2.0)
        let tiltDeg = ((Double.pi / 2.0) - clampedAlt) * 180.0 / Double.pi
        let az = azimuthAngle.isFinite ? Double(azimuthAngle) : 0.0
        let tx = min(max(tiltDeg * cos(az), -90.0), 90.0)
        let ty = min(max(tiltDeg * sin(az), -90.0), 90.0)
        return DesktopStylusMetadata(pointerType: "pen", pressure: normalizedForce, tiltX: tx, tiltY: ty)
    }

    static func fromMacTablet(pressure: Float, tiltX: CGFloat, tiltY: CGFloat) -> DesktopStylusMetadata {
        let p = pressure.isFinite ? min(max(Double(pressure), 0.0), 1.0) : 0.5
        let tx = tiltX.isFinite ? min(max(Double(tiltX) * 90.0, -90.0), 90.0) : 0.0
        let ty = tiltY.isFinite ? min(max(Double(tiltY) * 90.0, -90.0), 90.0) : 0.0
        return DesktopStylusMetadata(pointerType: "pen", pressure: p, tiltX: tx, tiltY: ty)
    }
}
struct DesktopPrecisionLoupeState: Equatable, Sendable {
    var screenPoint: CGPoint
    var normalizedX: Double
    var normalizedY: Double
    var logicalX: Double
    var logicalY: Double
}
struct DesktopPrecisionLoupeOverlay: View {
    @Environment(\.palette) private var p
    let state: DesktopPrecisionLoupeState
    let boxSize: CGSize
    private let diameter: CGFloat = 88

    private var loupeCenter: CGPoint {
        let half = diameter / 2.0
        let pad: CGFloat = 12
        let x = min(max(state.screenPoint.x, half + pad), max(half + pad, boxSize.width - half - pad))
        let preferredY = state.screenPoint.y - 78
        let y: CGFloat = preferredY >= (half + pad) ? preferredY : min(boxSize.height - half - pad, state.screenPoint.y + 78)
        return CGPoint(x: x, y: max(half + pad, y))
    }

    var body: some View {
        let center = loupeCenter
        VStack(spacing: 4) {
            ZStack {
                Circle()
                    .fill(p.stagePill.opacity(0.86))
                Circle()
                    .strokeBorder(p.stageText.opacity(0.92), lineWidth: 2)
                Rectangle()
                    .fill(p.accent.opacity(0.9))
                    .frame(width: 1, height: 26)
                Rectangle()
                    .fill(p.accent.opacity(0.9))
                    .frame(width: 26, height: 1)
                Circle()
                    .strokeBorder(p.accent, lineWidth: 1.5)
                    .frame(width: 8, height: 8)
            }
            .frame(width: diameter, height: diameter)
            .shadow(color: Color.black.opacity(0.45), radius: 8, x: 0, y: 3)

            Text("\(Int(state.logicalX.rounded())), \(Int(state.logicalY.rounded()))")
                .font(AppFont.font(.caption, weight: .semibold, design: .monospaced))
                .monospacedDigit()
                .foregroundStyle(p.stageText)
                .padding(.horizontal, 8)
                .padding(.vertical, 3)
                .background(p.stagePill.opacity(0.92), in: Capsule())
        }
        .position(center)
        .allowsHitTesting(false)
        .accessibilityHidden(true)
    }
}

enum DesktopTouchHitTestExclusion {
    static func excludedRects(
        canvasSize: CGSize,
        safeInsets: EdgeInsets,
        isFullscreenStage: Bool,
        hasTopBanner: Bool,
        isZoomed: Bool,
        zoomBadgeOnLeadingEdge: Bool,
        showCompactPill: Bool,
        isReconnecting: Bool,
        showText: Bool,
        hasInteractiveTopLeadingBanner: Bool = false,
        showBothTopLeadingBanners: Bool = false
    ) -> [CGRect] {
        guard canvasSize.width > 0, canvasSize.height > 0 else { return [] }
        let usableLeft = max(0, safeInsets.leading)
        let usableRight = max(usableLeft, canvasSize.width - max(0, safeInsets.trailing))
        let usableWidth = usableRight - usableLeft
        let topOffset: CGFloat = hasTopBanner ? 0 : max(0, safeInsets.top)
        let bottomOffset: CGFloat = showText ? 0 : max(0, safeInsets.bottom)
        var rects: [CGRect] = []

        if isFullscreenStage {
            if showCompactPill && usableWidth > 0 {
                let pillWidth = min(max(0, usableWidth - 32), 300)
                if pillWidth > 0 {
                    let pillX = usableLeft + (usableWidth - pillWidth) / 2.0
                    let pillY = topOffset + 2
                    rects.append(CGRect(x: pillX, y: pillY, width: pillWidth, height: 60))
                }
            }
            if isZoomed && usableWidth > 0 {
                let badgeWidth: CGFloat = min(104, usableWidth)
                let badgeY = topOffset + (showCompactPill ? 52 : 4)
                let badgeX = zoomBadgeOnLeadingEdge
                    ? (usableLeft + 8)
                    : max(usableLeft, usableRight - 8 - badgeWidth)
                rects.append(CGRect(x: badgeX, y: badgeY, width: badgeWidth, height: 52))
            }
        } else {
            if hasInteractiveTopLeadingBanner && usableWidth > 0 {
                let bannerWidth = min(max(0, usableWidth - 24), 340)
                let bannerHeight: CGFloat = showBothTopLeadingBanners ? 108 : 56
                rects.append(CGRect(x: usableLeft + 10, y: topOffset + 6, width: bannerWidth, height: bannerHeight))
            }
            if usableWidth > 0 {
                let isCompactBar = canvasSize.width < 540
                let barWidth = min(max(0, usableWidth - (isCompactBar ? 24 : 28)), isCompactBar ? 360 : 480)
                let barHeight: CGFloat = 60
                let barBottom = (isReconnecting ? 72 : 14) + bottomOffset
                let barY = max(0, canvasSize.height - barBottom - barHeight)
                let barX = isCompactBar
                    ? usableLeft + (usableWidth - barWidth) / 2.0
                    : max(usableLeft, usableRight - 14 - barWidth)
                rects.append(CGRect(x: barX, y: barY, width: barWidth, height: barHeight))
            }
        }

        if isReconnecting && usableWidth > 0 {
            let reconnectWidth = min(max(0, usableWidth - 28), 320)
            let reconnectHeight: CGFloat = 52
            let reconnectY = max(0, canvasSize.height - (14 + bottomOffset) - reconnectHeight)
            let reconnectX = usableLeft + (usableWidth - reconnectWidth) / 2.0
            rects.append(CGRect(x: reconnectX, y: reconnectY, width: reconnectWidth, height: reconnectHeight))
        }

        return rects
    }

    static func shouldExclude(_ point: CGPoint, excludedRects: [CGRect]) -> Bool {
        for rect in excludedRects where !rect.isNull && !rect.isEmpty {
            if rect.contains(point) { return true }
        }
        return false
    }
}
