// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/PebbleStageChromeLayout.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-stage-chrome.sh to update.

import SwiftUI

/// Unified fullscreen remote desktop HUD chrome shared across Pebble apps.
///
/// Layout invariants:
/// - Top floating 3-slot bar: leading circular Back/Close button, centered status/target capsule,
///   trailing Zoom-Reset pill when zoomed or circular Hide/Show Controls toggle when unzoomed.
/// - Bottom floating pill: ALWAYS centered horizontally on both phone (`< 540pt`) and tablet/desktop,
///   using native Liquid Glass on iOS/macOS 26+ (`.ultraThinMaterial` fallback on older OS) with
///   `44×44pt` minimum touch targets.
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
    public static var touchTargetSize: CGFloat { 44 }

    public init(
        isZoomed: Bool,
        zoomScale: CGFloat,
        onResetZoom: @escaping () -> Void,
        isControlsCollapsed: Binding<Bool>,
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

            VStack(spacing: 0) {
                HStack(spacing: 10) {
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
                                .padding(.horizontal, 12)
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
                            PebbleMotion.withMotion(PebbleMotion.panel, reduceMotion: reduceMotion) {
                                isControlsCollapsed.toggle()
                            }
                        } label: {
                            Image(systemName: isControlsCollapsed ? "chevron.down" : "chevron.up")
                                .font(.subheadline.weight(.semibold))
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
                .padding(.top, 8)
                .padding(.horizontal, 14)

                topBanner()
                    .padding(.top, 8)
                    .padding(.horizontal, 14)

                Spacer(minLength: 0)

                if !isControlsCollapsed {
                    keyboardOverlay()
                        .padding(.horizontal, 14)
                        .padding(.bottom, 8)
                        .transition(.move(edge: .bottom).combined(with: .opacity))

                    HStack(spacing: isCompact ? 4 : 6) {
                        bottomControls(isCompact)
                    }
                    .padding(.horizontal, isCompact ? 6 : 8)
                    .padding(.vertical, 5)
                    .pebbleStageGlassCapsule()
                    .padding(.horizontal, 14)
                    .padding(.bottom, 12)
                    .transition(.move(edge: .bottom).combined(with: .opacity))
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .animation(PebbleMotion.resolved(PebbleMotion.panel, reduceMotion: reduceMotion), value: isControlsCollapsed)
            .animation(PebbleMotion.resolved(PebbleMotion.view, reduceMotion: reduceMotion), value: isZoomed)
        }
    }
}

/// Standardized 44×44pt circular icon label for Pebble fullscreen remote desktop bars.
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
        Image(systemName: systemName)
            .font(.callout.weight(.semibold))
            .foregroundStyle(active ? accentColor : inkColor)
            .frame(
                width: PebbleStageChromeLayout<EmptyView, EmptyView, EmptyView, EmptyView, EmptyView>.touchTargetSize,
                height: PebbleStageChromeLayout<EmptyView, EmptyView, EmptyView, EmptyView, EmptyView>.touchTargetSize
            )
            .background(
                Circle().fill(active ? accentColor.opacity(0.18) : Color.clear)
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
    /// Native Liquid Glass capsule on iOS/macOS 26+ with `.ultraThinMaterial` fallback.
    @ViewBuilder
    func pebbleStageGlassCapsule() -> some View {
        if #available(iOS 26.0, macOS 26.0, *) {
            self.glassEffect(.regular.interactive(), in: Capsule())
        } else {
            self
                .background(.ultraThinMaterial, in: Capsule())
                .overlay(Capsule().stroke(Color.white.opacity(0.14), lineWidth: 1))
                .shadow(color: .black.opacity(0.38), radius: 12, y: 5)
        }
    }

    /// Native Liquid Glass circle on iOS/macOS 26+ with `.ultraThinMaterial` fallback.
    @ViewBuilder
    func pebbleStageGlassCircle() -> some View {
        if #available(iOS 26.0, macOS 26.0, *) {
            self.glassEffect(.regular.interactive(), in: Circle())
        } else {
            self
                .background(.ultraThinMaterial, in: Circle())
                .overlay(Circle().stroke(Color.white.opacity(0.14), lineWidth: 1))
                .shadow(color: .black.opacity(0.38), radius: 10, y: 4)
        }
    }
}
