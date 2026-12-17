// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/PebbleStageChromeLayout.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-stage-chrome.sh to update.

import SwiftUI

/// Unified fullscreen remote desktop HUD chrome shared across Pebble apps.
///
/// Layout invariants:
/// - Top floating 3-slot bar: leading Back/Close button, centered status/target capsule,
///   trailing Zoom-Reset pill when zoomed or circular Hide/Show Controls toggle when unzoomed.
/// - Bottom floating pill: ALWAYS centered horizontally on both phone (`< 540pt`) and tablet/desktop,
///   using a custom compact dark frosted capsule (no oversized native Liquid Glass bezel inflation)
///   with platform-appropriate compact targets (`28pt` on macOS, `40pt` on iOS/iPadOS).
/// - In fullscreen mode (`isFullScreenChromeHidden == true`), both top bar and bottom dock slide away
///   completely, leaving an invisible top-edge hover reveal strip.
public struct PebbleStageChromeLayout<
    TopLeading: View,
    TopCenter: View,
    TopBanner: View,
    KeyboardOverlay: View,
    BottomControls: View
>: View {
    public let isZoomed: Bool
    public let zoomScale: CGFloat
    public let onResetZoom: () -> Void
    @Binding public var isControlsCollapsed: Bool
    public let isFullScreenChromeHidden: Bool
    public let onHoverTopEdge: ((Bool) -> Void)?
    public let onHoverChrome: ((Bool) -> Void)?
    public let onCollapseTap: (() -> Void)?
    public let accentColor: Color
    public let inkColor: Color
    public let showControlsLabel: String
    public let hideControlsLabel: String
    public let resetZoomLabel: String

    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private let topLeading: (_ isCompact: Bool) -> TopLeading
    private let topCenter: (_ isCompact: Bool) -> TopCenter
    private let topBanner: () -> TopBanner
    private let keyboardOverlay: () -> KeyboardOverlay
    private let bottomControls: (_ isCompact: Bool) -> BottomControls

    public static var compactWidthBreakpoint: CGFloat { 540 }
    #if os(macOS)
    public static var touchTargetSize: CGFloat { 28 }
    #else
    public static var touchTargetSize: CGFloat { 40 }
    #endif

    public init(
        isZoomed: Bool,
        zoomScale: CGFloat,
        onResetZoom: @escaping () -> Void,
        isControlsCollapsed: Binding<Bool>,
        isFullScreenChromeHidden: Bool = false,
        onHoverTopEdge: ((Bool) -> Void)? = nil,
        onHoverChrome: ((Bool) -> Void)? = nil,
        onCollapseTap: (() -> Void)? = nil,
        accentColor: Color = Color(red: 0.478, green: 0.667, blue: 0.596),
        inkColor: Color = Color(red: 0.953, green: 0.945, blue: 0.933),
        showControlsLabel: String = "Show Controls",
        hideControlsLabel: String = "Hide Controls",
        resetZoomLabel: String = "Reset Zoom",
        @ViewBuilder topLeading: @escaping (_ isCompact: Bool) -> TopLeading,
        @ViewBuilder topCenter: @escaping (_ isCompact: Bool) -> TopCenter,
        @ViewBuilder topBanner: @escaping () -> TopBanner = { EmptyView() },
        @ViewBuilder keyboardOverlay: @escaping () -> KeyboardOverlay = { EmptyView() },
        @ViewBuilder bottomControls: @escaping (_ isCompact: Bool) -> BottomControls
    ) {
        self.isZoomed = isZoomed
        self.zoomScale = zoomScale
        self.onResetZoom = onResetZoom
        self._isControlsCollapsed = isControlsCollapsed
        self.isFullScreenChromeHidden = isFullScreenChromeHidden
        self.onHoverTopEdge = onHoverTopEdge
        self.onHoverChrome = onHoverChrome
        self.onCollapseTap = onCollapseTap
        self.accentColor = accentColor
        self.inkColor = inkColor
        self.showControlsLabel = showControlsLabel
        self.hideControlsLabel = hideControlsLabel
        self.resetZoomLabel = resetZoomLabel
        self.topLeading = topLeading
        self.topCenter = topCenter
        self.topBanner = topBanner
        self.keyboardOverlay = keyboardOverlay
        self.bottomControls = bottomControls
    }

    public var body: some View {
        GeometryReader { geo in
            let isCompact = geo.size.width < Self.compactWidthBreakpoint

            ZStack(alignment: .top) {
                VStack(spacing: 0) {
                    if !isFullScreenChromeHidden {
                        HStack(spacing: 8) {
                            topLeading(isCompact)

                            Spacer(minLength: 4)

                            topCenter(isCompact)

                            Spacer(minLength: 4)

                            if isZoomed {
                                Button {
                                    pebbleTriggerDesktopHaptic(.selection)
                                    onResetZoom()
                                } label: {
                                    Text(String(format: "%.1f×", zoomScale))
                                        .font(.caption.monospaced().weight(.semibold))
                                        .foregroundStyle(accentColor)
                                        .padding(.horizontal, 9)
                                        .frame(minWidth: Self.touchTargetSize, minHeight: Self.touchTargetSize)
                                        .pebbleStageGlassCapsule()
                                        .contentShape(Capsule())
                                }
                                .buttonStyle(PebbleInstantButtonStyle())
                                .accessibilityLabel(resetZoomLabel)
                                .help(resetZoomLabel)
                            } else {
                                Button {
                                    pebbleTriggerDesktopHaptic(.selection)
                                    if let onCollapseTap {
                                        onCollapseTap()
                                    } else {
                                        PebbleMotion.withMotion(PebbleMotion.panel, reduceMotion: reduceMotion) {
                                            isControlsCollapsed.toggle()
                                        }
                                    }
                                } label: {
                                    Image(systemName: isControlsCollapsed ? "chevron.down" : "chevron.up")
                                        .font(.caption.weight(.semibold))
                                        .foregroundStyle(inkColor)
                                        .frame(width: Self.touchTargetSize, height: Self.touchTargetSize)
                                        .pebbleStageGlassCircle()
                                        .contentShape(Circle())
                                }
                                .buttonStyle(PebbleInstantButtonStyle())
                                .accessibilityLabel(isControlsCollapsed ? showControlsLabel : hideControlsLabel)
                                .help(isControlsCollapsed ? showControlsLabel : hideControlsLabel)
                            }
                        }
                        .padding(.top, 6)
                        .padding(.horizontal, 10)
                        .onHover { hovering in
                            onHoverChrome?(hovering)
                        }
                        .transition(.move(edge: .top).combined(with: .opacity))
                    }

                    topBanner()
                        .padding(.top, 6)
                        .padding(.horizontal, 10)

                    Spacer(minLength: 0)

                    if !isControlsCollapsed && !isFullScreenChromeHidden {
                        keyboardOverlay()
                            .padding(.horizontal, 10)
                            .padding(.bottom, 6)
                            .transition(.move(edge: .bottom).combined(with: .opacity))

                        HStack(spacing: isCompact ? 3 : 4) {
                            bottomControls(isCompact)
                        }
                        .padding(.horizontal, 5)
                        .padding(.vertical, 3)
                        .pebbleStageGlassCapsule()
                        .onHover { hovering in
                            onHoverChrome?(hovering)
                        }
                        .padding(.horizontal, 10)
                        .padding(.bottom, 10)
                        .transition(.move(edge: .bottom).combined(with: .opacity))
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)

                if isFullScreenChromeHidden, onHoverTopEdge != nil {
                    Color.clear
                        .frame(maxWidth: .infinity)
                        .frame(height: 12)
                        .contentShape(Rectangle())
                        .onHover { hovering in
                            onHoverTopEdge?(hovering)
                        }
                }
            }
            .animation(PebbleMotion.resolved(PebbleMotion.panel, reduceMotion: reduceMotion), value: isControlsCollapsed)
            .animation(PebbleMotion.resolved(PebbleMotion.panel, reduceMotion: reduceMotion), value: isFullScreenChromeHidden)
            .animation(PebbleMotion.resolved(PebbleMotion.view, reduceMotion: reduceMotion), value: isZoomed)
        }
    }
}

/// Standardized compact circular icon label for Pebble fullscreen remote desktop bars.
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
        let size = PebbleStageChromeLayout<EmptyView, EmptyView, EmptyView, EmptyView, EmptyView>.touchTargetSize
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
}
