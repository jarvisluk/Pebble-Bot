// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/PebbleStageChromeLayout.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-stage-chrome.sh to update.

import SwiftUI

/// Edge to which the B1 ultra-stealth remote desktop control sliver docks.
public enum PebbleStageEdgeSide: String, CaseIterable, Sendable {
    case leading
    case trailing
}

/// Visual status tone surfaced on the B1 edge sliver & hover tab.
public enum PebbleStageStatusTone: Sendable {
    case connected
    case connecting
    case alert
    case offline
}

/// Unified Scheme B1 remote desktop HUD chrome shared across Pebble apps.
///
/// Layout invariants:
/// - Zero persistent top bar and zero persistent bottom dock on the remote desktop stage.
/// - Idle handle: a 3pt × 46pt flush edge sliver hugging the docked edge (`trailing` or `leading`)
///   with 0pt gap, resting opacity 0.24 (or amber highlight when `statusTone == .alert`).
/// - Generous invisible edge hit/hover zone expands on pointer hover into a 14pt × 64pt frosted tab
///   with status dot + grip bar; tap or inward swipe opens the Control Center Drawer/Sheet.
/// - Contextual on-stage overlays only: `topBanner` (e.g. View-Only / Taken-Over), Zoom-Reset pill
///   (only when `isZoomed`), and `keyboardOverlay` (only when keyboard accessory bar is active).
/// - Control Center Drawer: 296pt floating frosted side panel on wide viewports (`>= 540pt`),
///   or bottom sheet card with grabber on compact viewports (`< 540pt`).
public struct PebbleStageChromeLayout<
    TopBanner: View,
    KeyboardOverlay: View,
    DrawerContent: View
>: View {
    public let isZoomed: Bool
    public let zoomScale: CGFloat
    public let onResetZoom: () -> Void
    @Binding public var isDrawerOpen: Bool
    public let edgeSide: PebbleStageEdgeSide
    public let statusTone: PebbleStageStatusTone
    public let accentColor: Color
    public let inkColor: Color
    public let openControlsLabel: String
    public let closeControlsLabel: String
    public let resetZoomLabel: String

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var isEdgeHovered: Bool = false

    private let topBanner: () -> TopBanner
    private let keyboardOverlay: () -> KeyboardOverlay
    private let drawerContent: (_ isCompact: Bool) -> DrawerContent

    public static var compactWidthBreakpoint: CGFloat { 540 }
    #if os(macOS)
    public static var touchTargetSize: CGFloat { 28 }
    private static var edgeHitWidth: CGFloat { 24 }
    private static var edgeHitHeight: CGFloat { 96 }
    #else
    public static var touchTargetSize: CGFloat { 40 }
    private static var edgeHitWidth: CGFloat { 28 }
    private static var edgeHitHeight: CGFloat { 112 }
    #endif

    public init(
        isZoomed: Bool,
        zoomScale: CGFloat,
        onResetZoom: @escaping () -> Void,
        isDrawerOpen: Binding<Bool>,
        edgeSide: PebbleStageEdgeSide = .trailing,
        statusTone: PebbleStageStatusTone = .connected,
        accentColor: Color = Color(red: 0.478, green: 0.667, blue: 0.596),
        inkColor: Color = Color(red: 0.953, green: 0.945, blue: 0.933),
        openControlsLabel: String = "Open Controls",
        closeControlsLabel: String = "Close Controls",
        resetZoomLabel: String = "Reset Zoom",
        @ViewBuilder topBanner: @escaping () -> TopBanner = { EmptyView() },
        @ViewBuilder keyboardOverlay: @escaping () -> KeyboardOverlay = { EmptyView() },
        @ViewBuilder drawerContent: @escaping (_ isCompact: Bool) -> DrawerContent
    ) {
        self.isZoomed = isZoomed
        self.zoomScale = zoomScale
        self.onResetZoom = onResetZoom
        self._isDrawerOpen = isDrawerOpen
        self.edgeSide = edgeSide
        self.statusTone = statusTone
        self.accentColor = accentColor
        self.inkColor = inkColor
        self.openControlsLabel = openControlsLabel
        self.closeControlsLabel = closeControlsLabel
        self.resetZoomLabel = resetZoomLabel
        self.topBanner = topBanner
        self.keyboardOverlay = keyboardOverlay
        self.drawerContent = drawerContent
    }

    private var statusColor: Color {
        switch statusTone {
        case .connected: return accentColor
        case .connecting: return Color(red: 0.96, green: 0.62, blue: 0.04)
        case .alert: return Color(red: 0.96, green: 0.62, blue: 0.04)
        case .offline: return Color(red: 0.88, green: 0.34, blue: 0.32)
        }
    }

    private var sliverFillColor: Color {
        switch statusTone {
        case .alert:
            return Color(red: 0.96, green: 0.62, blue: 0.04).opacity(0.72)
        case .offline:
            return Color(red: 0.88, green: 0.34, blue: 0.32).opacity(0.72)
        case .connecting:
            return Color(red: 0.96, green: 0.62, blue: 0.04).opacity(0.54)
        case .connected:
            return Color.white.opacity(0.24)
        }
    }

    public var body: some View {
        GeometryReader { geo in
            let isCompact = geo.size.width < Self.compactWidthBreakpoint

            ZStack {
                // 1. Contextual top banner + optional Zoom-Reset pill + bottom keyboard overlay
                VStack(spacing: 0) {
                    ZStack(alignment: .top) {
                        topBanner()
                            .padding(.top, 8)
                            .padding(.horizontal, 12)

                        if isZoomed {
                            HStack {
                                if edgeSide == .leading {
                                    Spacer(minLength: 0)
                                }
                                Button {
                                    pebbleTriggerDesktopHaptic(.selection)
                                    onResetZoom()
                                } label: {
                                    Text(String(format: "%.1f×", zoomScale))
                                        .font(.caption.monospaced().weight(.semibold))
                                        .foregroundStyle(accentColor)
                                        .padding(.horizontal, 10)
                                        .frame(minWidth: Self.touchTargetSize, minHeight: Self.touchTargetSize)
                                        .pebbleStageGlassCapsule()
                                        .contentShape(Capsule())
                                }
                                .buttonStyle(PebbleInstantButtonStyle())
                                .accessibilityLabel(resetZoomLabel)
                                .help(resetZoomLabel)
                                if edgeSide == .trailing {
                                    Spacer(minLength: 0)
                                }
                            }
                            .padding(.top, 8)
                            .padding(.horizontal, 12)
                            .transition(.scale(scale: 0.92).combined(with: .opacity))
                        }
                    }

                    Spacer(minLength: 0)

                    keyboardOverlay()
                        .padding(.horizontal, 10)
                        .padding(.bottom, 10)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)

                // 2. Ultra-stealth 3pt flush edge sliver (hidden while drawer is open)
                if !isDrawerOpen {
                    edgeHandleView
                        .frame(
                            maxWidth: .infinity,
                            maxHeight: .infinity,
                            alignment: edgeSide == .trailing ? .trailing : .leading
                        )
                        .transition(.opacity)
                }

                // 3. Control Center Drawer / Sheet overlay
                if isDrawerOpen {
                    Color.black.opacity(isCompact ? 0.34 : 0.22)
                        .ignoresSafeArea()
                        .contentShape(Rectangle())
                        .onTapGesture {
                            closeDrawer()
                        }
                        .accessibilityAddTraits(.isButton)
                        .accessibilityLabel(closeControlsLabel)
                        .transition(.opacity)

                    if isCompact {
                        compactSheetView(maxHeight: min(geo.size.height * 0.78, 560))
                            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .bottom)
                            .transition(.move(edge: .bottom).combined(with: .opacity))
                    } else {
                        wideSidePanelView(maxHeight: max(geo.size.height - 24, 240))
                            .frame(
                                maxWidth: .infinity,
                                maxHeight: .infinity,
                                alignment: edgeSide == .trailing ? .trailing : .leading
                            )
                            .transition(
                                .move(edge: edgeSide == .trailing ? .trailing : .leading)
                                    .combined(with: .opacity)
                            )
                    }
                }
            }
            .animation(PebbleMotion.resolved(PebbleMotion.panel, reduceMotion: reduceMotion), value: isDrawerOpen)
            .animation(PebbleMotion.resolved(PebbleMotion.view, reduceMotion: reduceMotion), value: isZoomed)
            .animation(PebbleMotion.resolved(PebbleMotion.fast, reduceMotion: reduceMotion), value: isEdgeHovered)
        }
    }

    private var edgeHandleView: some View {
        let isTrailing = edgeSide == .trailing
        let sliverShape = UnevenRoundedRectangle(
            topLeadingRadius: isTrailing ? 3 : 0,
            bottomLeadingRadius: isTrailing ? 3 : 0,
            bottomTrailingRadius: isTrailing ? 0 : 3,
            topTrailingRadius: isTrailing ? 0 : 3,
            style: .continuous
        )
        let tabShape = UnevenRoundedRectangle(
            topLeadingRadius: isTrailing ? 10 : 0,
            bottomLeadingRadius: isTrailing ? 10 : 0,
            bottomTrailingRadius: isTrailing ? 0 : 10,
            topTrailingRadius: isTrailing ? 0 : 10,
            style: .continuous
        )

        return ZStack(alignment: isTrailing ? .trailing : .leading) {
            if isEdgeHovered {
                VStack(spacing: 6) {
                    Circle()
                        .fill(statusColor)
                        .frame(width: 5, height: 5)
                    Capsule()
                        .fill(inkColor.opacity(0.68))
                        .frame(width: 2.5, height: 18)
                }
                .frame(width: 14, height: 64)
                .background(.ultraThinMaterial, in: tabShape)
                .background(Color(red: 0.08, green: 0.08, blue: 0.09).opacity(0.76), in: tabShape)
                .overlay(tabShape.stroke(Color.white.opacity(0.16), lineWidth: 0.75))
                .shadow(color: .black.opacity(0.32), radius: 8, y: 2)
            } else {
                sliverShape
                    .fill(sliverFillColor)
                    .frame(width: 3, height: 46)
            }
        }
        .frame(width: Self.edgeHitWidth, height: Self.edgeHitHeight, alignment: isTrailing ? .trailing : .leading)
        .contentShape(Rectangle())
        .onHover { hovering in
            isEdgeHovered = hovering
        }
        .onTapGesture {
            openDrawer()
        }
        .gesture(
            DragGesture(minimumDistance: 12)
                .onEnded { value in
                    let inward = isTrailing ? -value.translation.width : value.translation.width
                    if inward > 18 {
                        openDrawer()
                    }
                }
        )
        .accessibilityElement(children: .ignore)
        .accessibilityAddTraits(.isButton)
        .accessibilityLabel(openControlsLabel)
        .help(openControlsLabel)
    }

    private func wideSidePanelView(maxHeight: CGFloat) -> some View {
        ScrollView(.vertical, showsIndicators: false) {
            VStack(alignment: .leading, spacing: 12) {
                drawerContent(false)
            }
            .padding(14)
        }
        .frame(width: 296)
        .frame(maxHeight: maxHeight)
        .fixedSize(horizontal: false, vertical: true)
        .pebbleStageGlassPanel(cornerRadius: 18)
        .padding(.vertical, 12)
        .padding(edgeSide == .trailing ? .trailing : .leading, 12)
    }

    private func compactSheetView(maxHeight: CGFloat) -> some View {
        VStack(spacing: 0) {
            Capsule()
                .fill(Color.white.opacity(0.28))
                .frame(width: 36, height: 4)
                .padding(.top, 10)
                .padding(.bottom, 6)

            ScrollView(.vertical, showsIndicators: false) {
                VStack(alignment: .leading, spacing: 12) {
                    drawerContent(true)
                }
                .padding(.horizontal, 14)
                .padding(.top, 4)
                .padding(.bottom, 18)
            }
        }
        .frame(maxWidth: .infinity)
        .frame(maxHeight: maxHeight)
        .fixedSize(horizontal: false, vertical: true)
        .background(
            UnevenRoundedRectangle(
                topLeadingRadius: 22,
                bottomLeadingRadius: 0,
                bottomTrailingRadius: 0,
                topTrailingRadius: 22,
                style: .continuous
            )
            .fill(.ultraThinMaterial)
        )
        .background(
            UnevenRoundedRectangle(
                topLeadingRadius: 22,
                bottomLeadingRadius: 0,
                bottomTrailingRadius: 0,
                topTrailingRadius: 22,
                style: .continuous
            )
            .fill(Color(red: 0.08, green: 0.08, blue: 0.09).opacity(0.86))
        )
        .overlay(
            UnevenRoundedRectangle(
                topLeadingRadius: 22,
                bottomLeadingRadius: 0,
                bottomTrailingRadius: 0,
                topTrailingRadius: 22,
                style: .continuous
            )
            .stroke(Color.white.opacity(0.14), lineWidth: 0.75)
        )
        .shadow(color: .black.opacity(0.42), radius: 20, y: -4)
        .gesture(
            DragGesture(minimumDistance: 16)
                .onEnded { value in
                    if value.translation.height > 44 {
                        closeDrawer()
                    }
                }
        )
    }

    private func openDrawer() {
        pebbleTriggerDesktopHaptic(.selection)
        isEdgeHovered = false
        PebbleMotion.withMotion(PebbleMotion.panel, reduceMotion: reduceMotion) {
            isDrawerOpen = true
        }
    }

    private func closeDrawer() {
        pebbleTriggerDesktopHaptic(.selection)
        PebbleMotion.withMotion(PebbleMotion.panel, reduceMotion: reduceMotion) {
            isDrawerOpen = false
        }
    }
}

/// 2×2 quick action tile for the Scheme B1 Control Center Drawer/Sheet.
public struct PebbleStageDrawerTile: View {
    public let systemName: String
    public let title: String
    public let subtitle: String?
    public let active: Bool
    public let accentColor: Color
    public let inkColor: Color
    public let action: () -> Void

    public init(
        systemName: String,
        title: String,
        subtitle: String? = nil,
        active: Bool = false,
        accentColor: Color = Color(red: 0.478, green: 0.667, blue: 0.596),
        inkColor: Color = Color(red: 0.953, green: 0.945, blue: 0.933),
        action: @escaping () -> Void
    ) {
        self.systemName = systemName
        self.title = title
        self.subtitle = subtitle
        self.active = active
        self.accentColor = accentColor
        self.inkColor = inkColor
        self.action = action
    }

    public var body: some View {
        Button {
            pebbleTriggerDesktopHaptic(.selection)
            action()
        } label: {
            VStack(alignment: .leading, spacing: 6) {
                HStack {
                    Image(systemName: systemName)
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(active ? accentColor : inkColor)
                    Spacer(minLength: 0)
                    if active {
                        Circle()
                            .fill(accentColor)
                            .frame(width: 6, height: 6)
                    }
                }
                Text(title)
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(inkColor)
                    .lineLimit(1)
                if let subtitle, !subtitle.isEmpty {
                    Text(subtitle)
                        .font(.caption2)
                        .foregroundStyle(inkColor.opacity(0.62))
                        .lineLimit(1)
                }
            }
            .padding(10)
            .frame(maxWidth: .infinity, minHeight: 56, alignment: .leading)
            .background(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .fill(active ? accentColor.opacity(0.18) : Color.white.opacity(0.06))
            )
            .overlay(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .stroke(active ? accentColor.opacity(0.45) : Color.white.opacity(0.10), lineWidth: 0.75)
            )
            .contentShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
        }
        .buttonStyle(PebbleInstantButtonStyle())
    }
}

/// Full-width action or toggle row for the Scheme B1 Control Center Drawer/Sheet.
public struct PebbleStageDrawerRow: View {
    public let systemName: String
    public let title: String
    public let value: String?
    public let active: Bool
    public let destructive: Bool
    public let accentColor: Color
    public let inkColor: Color
    public let action: () -> Void

    public init(
        systemName: String,
        title: String,
        value: String? = nil,
        active: Bool = false,
        destructive: Bool = false,
        accentColor: Color = Color(red: 0.478, green: 0.667, blue: 0.596),
        inkColor: Color = Color(red: 0.953, green: 0.945, blue: 0.933),
        action: @escaping () -> Void
    ) {
        self.systemName = systemName
        self.title = title
        self.value = value
        self.active = active
        self.destructive = destructive
        self.accentColor = accentColor
        self.inkColor = inkColor
        self.action = action
    }

    public var body: some View {
        let fg: Color = destructive
            ? Color(red: 0.95, green: 0.42, blue: 0.40)
            : (active ? accentColor : inkColor)

        Button {
            pebbleTriggerDesktopHaptic(.selection)
            action()
        } label: {
            HStack(spacing: 10) {
                Image(systemName: systemName)
                    .font(.subheadline.weight(.medium))
                    .foregroundStyle(fg)
                    .frame(width: 20)
                Text(title)
                    .font(.subheadline.weight(.medium))
                    .foregroundStyle(destructive ? fg : inkColor)
                    .lineLimit(1)
                Spacer(minLength: 4)
                if let value, !value.isEmpty {
                    Text(value)
                        .font(.caption.weight(.medium))
                        .foregroundStyle(active ? accentColor : inkColor.opacity(0.62))
                        .lineLimit(1)
                }
            }
            .padding(.horizontal, 10)
            .frame(maxWidth: .infinity, minHeight: 38, alignment: .leading)
            .background(
                RoundedRectangle(cornerRadius: 10, style: .continuous)
                    .fill(
                        destructive
                            ? Color(red: 0.88, green: 0.34, blue: 0.32).opacity(0.12)
                            : (active ? accentColor.opacity(0.14) : Color.white.opacity(0.05))
                    )
            )
            .overlay(
                RoundedRectangle(cornerRadius: 10, style: .continuous)
                    .stroke(
                        destructive
                            ? Color(red: 0.88, green: 0.34, blue: 0.32).opacity(0.28)
                            : Color.white.opacity(0.08),
                        lineWidth: 0.75
                    )
            )
            .contentShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
        }
        .buttonStyle(PebbleInstantButtonStyle())
    }
}

/// Standardized compact circular icon label for Pebble remote desktop controls.
public struct PebbleStageBarIcon: View {
    public let systemName: String
    public let active: Bool
    public let accentColor: Color
    public let inkColor: Color

    public init(
        systemName: String,
        active: Bool = false,
        accentColor: Color = Color(red: 0.478, green: 0.667, blue: 0.596),
        inkColor: Color = Color(red: 0.953, green: 0.945, blue: 0.933)
    ) {
        self.systemName = systemName
        self.active = active
        self.accentColor = accentColor
        self.inkColor = inkColor
    }

    public var body: some View {
        let size = PebbleStageChromeLayout<EmptyView, EmptyView, EmptyView>.touchTargetSize
        #if os(macOS)
        let iconFont: Font = .system(size: 12.5, weight: .semibold)
        #else
        let iconFont: Font = .subheadline.weight(.semibold)
        #endif
        Image(systemName: systemName)
            .font(iconFont)
            .foregroundStyle(active ? accentColor : inkColor)
            .frame(width: size, height: size)
            .background(
                Circle().fill(active ? accentColor.opacity(0.20) : Color.clear)
            )
            .contentShape(Circle())
    }
}

/// Zero-delay button style with instant tactile press-down feedback for remote desktop controls.
public struct PebbleInstantButtonStyle: ButtonStyle {
    public init() {}

    public func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .scaleEffect(configuration.isPressed ? 0.94 : 1.0)
            .opacity(configuration.isPressed ? 0.72 : 1.0)
            .animation(.easeOut(duration: 0.06), value: configuration.isPressed)
    }
}

public extension View {
    /// Custom compact dark frosted HUD capsule (avoids oversized native Liquid Glass bezels).
    @ViewBuilder
    func pebbleStageGlassCapsule() -> some View {
        self
            .background(.ultraThinMaterial, in: Capsule())
            .background(Color(red: 0.07, green: 0.07, blue: 0.08).opacity(0.64), in: Capsule())
            .overlay(Capsule().stroke(Color.white.opacity(0.14), lineWidth: 0.75))
            .shadow(color: .black.opacity(0.32), radius: 8, y: 3)
    }

    /// Custom compact dark frosted HUD circle (avoids oversized native Liquid Glass bezels).
    @ViewBuilder
    func pebbleStageGlassCircle() -> some View {
        self
            .background(.ultraThinMaterial, in: Circle())
            .background(Color(red: 0.07, green: 0.07, blue: 0.08).opacity(0.64), in: Circle())
            .overlay(Circle().stroke(Color.white.opacity(0.14), lineWidth: 0.75))
            .shadow(color: .black.opacity(0.32), radius: 8, y: 3)
    }

    /// Dark frosted panel surface for the Scheme B1 Control Center Drawer.
    @ViewBuilder
    func pebbleStageGlassPanel(cornerRadius: CGFloat = 18) -> some View {
        let shape = RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
        self
            .background(.ultraThinMaterial, in: shape)
            .background(Color(red: 0.08, green: 0.08, blue: 0.09).opacity(0.84), in: shape)
            .overlay(shape.stroke(Color.white.opacity(0.14), lineWidth: 0.75))
            .shadow(color: .black.opacity(0.42), radius: 18, y: 6)
    }
}
