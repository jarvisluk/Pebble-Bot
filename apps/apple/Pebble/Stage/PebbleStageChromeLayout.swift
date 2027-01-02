// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/PebbleStageChromeLayout.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-stage-chrome.sh to update.

import SwiftUI
#if os(macOS)
import AppKit
#endif

private struct PebbleStageAnimationsActiveKey: EnvironmentKey {
    static let defaultValue: Bool = true
}

private struct PebbleStageAnimationIntervalKey: EnvironmentKey {
    static let defaultValue: TimeInterval? = 1.0 / 24.0
}

public extension EnvironmentValues {
    /// Controls whether stage chrome animations (such as `PebbleHealthMascotView`'s
    /// `TimelineView` and `PebbleDesktopHealthDock`'s background sampling) are permitted to run.
    /// Defaults to `true`; set to `false` when the hosting window/tab is hidden, occluded, backgrounded, or energy-paused.
    var pebbleStageAnimationsActive: Bool {
        get { self[PebbleStageAnimationsActiveKey.self] }
        set { self[PebbleStageAnimationsActiveKey.self] = newValue }
    }

    /// Optional minimum tick interval for stage chrome `TimelineView` animations.
    /// Defaults to 24fps (`1.0 / 24.0`); set to a lower cadence (e.g. 12fps/6fps) or `nil` (paused) under energy budgets.
    var pebbleStageAnimationInterval: TimeInterval? {
        get { self[PebbleStageAnimationIntervalKey.self] }
        set { self[PebbleStageAnimationIntervalKey.self] = newValue }
    }
}

/// Pure policy deciding whether stage chrome animations and periodic telemetry polling should pause.
public enum PebbleStageActivityPolicy {
    public static func shouldPauseAnimation(
        scenePhase: ScenePhase,
        animationsActive: Bool,
        isAppActive: Bool = true,
        isWindowVisible: Bool = true
    ) -> Bool {
        scenePhase != .active || !animationsActive || !isAppActive || !isWindowVisible
    }
}

#if os(macOS)
/// Zero-cost AppKit helper observing `NSApplication` activation/hide state and host `NSWindow`
/// occlusion/miniaturization so macOS backgrounded or occluded windows pause `TimelineView` and polling.
private struct PebbleMacVisibilityObserver: NSViewRepresentable {
    let onVisibilityChange: (_ isAppActive: Bool, _ isWindowVisible: Bool) -> Void

    func makeNSView(context: Context) -> ObserverView {
        let view = ObserverView()
        view.onVisibilityChange = onVisibilityChange
        return view
    }

    func updateNSView(_ nsView: ObserverView, context: Context) {
        nsView.onVisibilityChange = onVisibilityChange
    }

    static func dismantleNSView(_ nsView: ObserverView, coordinator: ()) {
        nsView.tearDownObservers()
    }

    final class ObserverView: NSView {
        var onVisibilityChange: ((_ isAppActive: Bool, _ isWindowVisible: Bool) -> Void)?
        private var observers: [NSObjectProtocol] = []
        private var lastReportedAppActive: Bool?
        private var lastReportedWindowVisible: Bool?

        override func hitTest(_ point: NSPoint) -> NSView? { nil }

        deinit {
            tearDownObservers()
        }

        func tearDownObservers() {
            for token in observers {
                NotificationCenter.default.removeObserver(token)
            }
            observers.removeAll()
        }

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            tearDownObservers()
            guard let window else { return }

            let center = NotificationCenter.default
            let report: @Sendable (Notification) -> Void = { [weak self] _ in
                DispatchQueue.main.async { [weak self] in
                    self?.reportCurrentState()
                }
            }
            observers = [
                center.addObserver(forName: NSApplication.didBecomeActiveNotification, object: nil, queue: .main, using: report),
                center.addObserver(forName: NSApplication.didResignActiveNotification, object: nil, queue: .main, using: report),
                center.addObserver(forName: NSApplication.didHideNotification, object: nil, queue: .main, using: report),
                center.addObserver(forName: NSApplication.didUnhideNotification, object: nil, queue: .main, using: report),
                center.addObserver(forName: NSWindow.didChangeOcclusionStateNotification, object: window, queue: .main, using: report),
                center.addObserver(forName: NSWindow.didMiniaturizeNotification, object: window, queue: .main, using: report),
                center.addObserver(forName: NSWindow.didDeminiaturizeNotification, object: window, queue: .main, using: report),
            ]
            reportCurrentState()
        }

        private func reportCurrentState() {
            let appActive: Bool
            if let app = NSApp {
                appActive = app.isActive && !app.isHidden
            } else {
                appActive = true
            }
            let windowVisible: Bool
            if let window {
                windowVisible = !window.isMiniaturized && window.occlusionState.contains(.visible)
            } else {
                windowVisible = true
            }
            if lastReportedAppActive == appActive && lastReportedWindowVisible == windowVisible {
                return
            }
            lastReportedAppActive = appActive
            lastReportedWindowVisible = windowVisible
            onVisibilityChange?(appActive, windowVisible)
        }
    }
}
#endif

/// Edge to which the B1 ultra-stealth remote desktop control sliver docks.
public enum PebbleStageEdgeSide: String, CaseIterable, Sendable {
    case leading
    case trailing

    /// Resolves edge snap side when dragging the floating Pebble pill horizontally.
    /// Crossing >= 35% of the viewport width (min 110pt) toward the opposite side snaps to that side.
    public static func resolvedByDrag(
        current: PebbleStageEdgeSide,
        translationX: CGFloat,
        viewportWidth: CGFloat
    ) -> PebbleStageEdgeSide {
        let threshold = max(viewportWidth * 0.35, 110)
        switch current {
        case .trailing:
            return translationX <= -threshold ? .leading : .trailing
        case .leading:
            return translationX >= threshold ? .trailing : .leading
        }
    }
}

/// Visual status tone surfaced on the B1 edge sliver & hover tab.
public enum PebbleStageStatusTone: Sendable {
    case connected
    case connecting
    case alert
    case offline
}

/// Optional configuration for the mobile floating top control pill.
/// Displayed on all touch platforms (iOS and iPadOS, including tablet viewports) when provided,
/// while macOS keeps Scheme B1 edge chrome.
public struct PebbleStageCompactTopPillConfig: Sendable {
    public var fpsText: String?
    public var isKeyboardActive: Bool
    public var autoFadeDelay: TimeInterval
    public var backLabel: String
    public var keyboardLabel: String
    public var menuLabel: String
    public var onBack: @Sendable () -> Void
    public var onToggleKeyboard: @Sendable () -> Void
    public var onOpenMenu: (@Sendable () -> Void)?

    public init(
        fpsText: String? = nil,
        isKeyboardActive: Bool = false,
        autoFadeDelay: TimeInterval = 3.5,
        backLabel: String = "Back",
        keyboardLabel: String = "Keyboard",
        menuLabel: String = "Controls",
        onBack: @escaping @Sendable () -> Void,
        onToggleKeyboard: @escaping @Sendable () -> Void,
        onOpenMenu: (@Sendable () -> Void)? = nil
    ) {
        self.fpsText = fpsText
        self.isKeyboardActive = isKeyboardActive
        self.autoFadeDelay = autoFadeDelay
        self.backLabel = backLabel
        self.keyboardLabel = keyboardLabel
        self.menuLabel = menuLabel
        self.onBack = onBack
        self.onToggleKeyboard = onToggleKeyboard
        self.onOpenMenu = onOpenMenu
    }
}

/// Pure platform & viewport presentation policy for `PebbleStageChromeLayout`.
///
/// - Touch platforms (`isTouchPlatform == true`, i.e. iOS & iPadOS `#if !os(macOS)`):
///   always show the mobile floating top pill when `hasCompactTopPill` is `true` (hiding the
///   desktop edge anchor across both iPhone and iPad sizes such as 1024×768 / 1366×1024) and
///   always present the control menu in a native bottom `.sheet`.
/// - Desktop platforms (`isTouchPlatform == false`, i.e. macOS `#if os(macOS)`):
///   always keep the Scheme B1 edge anchor and floating side panel drawer regardless of size.
public struct PebbleStageChromePresentation: Equatable, Sendable {
    public let showCompactPill: Bool
    public let useNativeCompactSheet: Bool
    public let showEdgeAnchor: Bool

    public init(
        showCompactPill: Bool,
        useNativeCompactSheet: Bool,
        showEdgeAnchor: Bool
    ) {
        self.showCompactPill = showCompactPill
        self.useNativeCompactSheet = useNativeCompactSheet
        self.showEdgeAnchor = showEdgeAnchor
    }

    public static func resolve(
        viewportSize: CGSize,
        isTouchPlatform: Bool,
        hasCompactTopPill: Bool,
        isDrawerOpen: Bool = false,
        isKeyboardOpen: Bool = false
    ) -> PebbleStageChromePresentation {
        _ = viewportSize
        let showCompactPill: Bool
        let useNativeCompactSheet: Bool
        if isTouchPlatform {
            useNativeCompactSheet = true
            showCompactPill = hasCompactTopPill
        } else {
            useNativeCompactSheet = false
            showCompactPill = false
        }
        let showEdgeAnchor = !isDrawerOpen && !isKeyboardOpen && !showCompactPill
        return PebbleStageChromePresentation(
            showCompactPill: showCompactPill,
            useNativeCompactSheet: useNativeCompactSheet,
            showEdgeAnchor: showEdgeAnchor
        )
    }

    public static func resolveForCurrentPlatform(
        viewportSize: CGSize,
        hasCompactTopPill: Bool,
        isDrawerOpen: Bool = false,
        isKeyboardOpen: Bool = false
    ) -> PebbleStageChromePresentation {
        #if os(macOS)
        return resolve(
            viewportSize: viewportSize,
            isTouchPlatform: false,
            hasCompactTopPill: hasCompactTopPill,
            isDrawerOpen: isDrawerOpen,
            isKeyboardOpen: isKeyboardOpen
        )
        #else
        return resolve(
            viewportSize: viewportSize,
            isTouchPlatform: true,
            hasCompactTopPill: hasCompactTopPill,
            isDrawerOpen: isDrawerOpen,
            isKeyboardOpen: isKeyboardOpen
        )
        #endif
    }
}

/// Unified Scheme B1 remote desktop HUD chrome shared across Pebble apps.
///
/// Layout invariants:
/// - Zero persistent top bar and zero persistent bottom dock on macOS desktop viewports.
/// - On touch platforms (iOS & iPadOS, across both iPhone and iPad viewports), an optional
///   auto-fading floating top pill (`[‹] · [● FPS] · [Keyboard] · [⋯]`) clears OS edge-swipe
///   back-gesture zones and hides the desktop edge anchor.
/// - Idle macOS desktop handle: a 3pt × 46pt flush edge sliver hugging the docked edge (`trailing`
///   or `leading`) with 0pt gap, resting opacity 0.24 (or amber highlight when `statusTone == .alert`).
/// - Control Center Drawer: 320pt floating frosted side panel on macOS, or native `.sheet` with
///   `.presentationDetents([.medium, .large])` and visible drag indicator on all iOS & iPadOS viewports.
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
    public let healthDockStrings: PebbleDesktopHealthDockStrings
    public let healthProvider: (() -> PebbleDesktopHealthMetrics)?
    public let onLowerQuality: (() -> Void)?
    public let onRefreshStream: (() -> Void)?
    public let compactTopPill: PebbleStageCompactTopPillConfig?
    public let isKeyboardOpen: Bool
    public let onEdgeSideChange: ((PebbleStageEdgeSide) -> Void)?
    public let onLongPressPill: (() -> Void)?

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var isEdgeHovered: Bool = false

    private let topBanner: () -> TopBanner
    private let keyboardOverlay: () -> KeyboardOverlay
    private let drawerContent: (_ isCompact: Bool) -> DrawerContent

    public static var compactWidthBreakpoint: CGFloat { 540 }
    public static var compactHeightBreakpoint: CGFloat { 500 }
    public static var touchMinimumTargetSize: CGFloat { 44 }
    #if os(macOS)
    public static var touchTargetSize: CGFloat { 28 }
    private static var edgeHitWidth: CGFloat { 24 }
    private static var edgeHitHeight: CGFloat { 96 }
    #else
    public static var touchTargetSize: CGFloat { touchMinimumTargetSize }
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
        healthDockStrings: PebbleDesktopHealthDockStrings = .default,
        healthProvider: (() -> PebbleDesktopHealthMetrics)? = nil,
        onLowerQuality: (() -> Void)? = nil,
        onRefreshStream: (() -> Void)? = nil,
        compactTopPill: PebbleStageCompactTopPillConfig? = nil,
        isKeyboardOpen: Bool = false,
        onEdgeSideChange: ((PebbleStageEdgeSide) -> Void)? = nil,
        onLongPressPill: (() -> Void)? = nil,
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
        self.healthDockStrings = healthDockStrings
        self.healthProvider = healthProvider
        self.onLowerQuality = onLowerQuality
        self.onRefreshStream = onRefreshStream
        self.compactTopPill = compactTopPill
        self.isKeyboardOpen = isKeyboardOpen
        self.onEdgeSideChange = onEdgeSideChange
        self.onLongPressPill = onLongPressPill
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
            let presentation = PebbleStageChromePresentation.resolveForCurrentPlatform(
                viewportSize: geo.size,
                hasCompactTopPill: compactTopPill != nil,
                isDrawerOpen: isDrawerOpen,
                isKeyboardOpen: isKeyboardOpen
            )
            let useNativeCompactSheet = presentation.useNativeCompactSheet
            let showCompactPill = presentation.showCompactPill
            let showEdgeAnchor = presentation.showEdgeAnchor
            let compactSheetBinding = Binding<Bool>(
                get: { isDrawerOpen && useNativeCompactSheet },
                set: { presented in
                    if !presented && isDrawerOpen {
                        closeDrawer()
                    } else if presented && !isDrawerOpen {
                        openDrawer()
                    }
                }
            )

            ZStack {
                // 1. Contextual top banner + optional mobile top pill + optional Zoom-Reset pill + bottom keyboard overlay
                VStack(spacing: 0) {
                    ZStack(alignment: .top) {
                        topBanner()
                            .padding(.top, showCompactPill ? 64 : 8)
                            .padding(.horizontal, 12)

                        if let compactTopPill, showCompactPill {
                            PebbleStageCompactTopPill(
                                config: compactTopPill,
                                statusTone: statusTone,
                                accentColor: accentColor,
                                inkColor: inkColor,
                                isDrawerOpen: isDrawerOpen,
                                onDefaultOpenMenu: { openDrawer() }
                            )
                            .padding(.top, 8)
                            .padding(.horizontal, 28)
                            .zIndex(20)
                            .transition(.opacity)
                        }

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
                            .padding(.top, showCompactPill ? 64 : 8)
                            .padding(.horizontal, 12)
                            .zIndex(10)
                            .transition(.scale(scale: 0.92).combined(with: .opacity))
                        }
                    }

                    Spacer(minLength: 0)

                    keyboardOverlay()
                        .padding(.horizontal, 10)
                        .padding(.bottom, 10)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .zIndex(10)

                // 2. Resting edge anchor (macOS floating Pebble pill; hidden on iOS/iPadOS when top pill is present, or when drawer/keyboard is open)
                if showEdgeAnchor {
                    if let healthProvider {
                        PebbleDesktopHealthDock(
                            edgeSide: edgeSide,
                            accentColor: accentColor,
                            inkColor: inkColor,
                            openControlsLabel: openControlsLabel,
                            strings: healthDockStrings,
                            metricsProvider: healthProvider,
                            onOpenControlCenter: { openDrawer() },
                            onLowerQuality: onLowerQuality,
                            onRefreshStream: onRefreshStream,
                            containerWidth: geo.size.width,
                            isZoomed: isZoomed,
                            onResetZoom: onResetZoom,
                            onEdgeSideChange: onEdgeSideChange,
                            onLongPressPill: onLongPressPill
                        )
                        .frame(
                            maxWidth: .infinity,
                            maxHeight: .infinity,
                            alignment: edgeSide == .trailing ? .trailing : .leading
                        )
                        .zIndex(20)
                        .transition(.opacity)
                    } else {
                        edgeHandleView(viewportWidth: geo.size.width)
                            .frame(
                                maxWidth: .infinity,
                                maxHeight: .infinity,
                                alignment: edgeSide == .trailing ? .trailing : .leading
                            )
                            .zIndex(20)
                            .transition(.opacity)
                    }
                }

                // 3. macOS desktop floating side panel (iOS & iPadOS use native .sheet below)
                if isDrawerOpen && !useNativeCompactSheet {
                    Color.black.opacity(0.22)
                        .ignoresSafeArea()
                        .contentShape(Rectangle())
                        .onTapGesture {
                            closeDrawer()
                        }
                        .accessibilityAddTraits(.isButton)
                        .accessibilityLabel(closeControlsLabel)
                        .zIndex(30)
                        .transition(.opacity)

                    wideSidePanelView(maxHeight: max(geo.size.height - 24, 240))
                        .frame(
                            maxWidth: .infinity,
                            maxHeight: .infinity,
                            alignment: edgeSide == .trailing ? .trailing : .leading
                        )
                        .zIndex(31)
                        .transition(
                            .move(edge: edgeSide == .trailing ? .trailing : .leading)
                                .combined(with: .opacity)
                        )
                }
            }
            .animation(PebbleMotion.resolved(PebbleMotion.panel, reduceMotion: reduceMotion), value: isDrawerOpen)
            .animation(PebbleMotion.resolved(PebbleMotion.view, reduceMotion: reduceMotion), value: isZoomed)
            .animation(PebbleMotion.resolved(PebbleMotion.fast, reduceMotion: reduceMotion), value: isEdgeHovered)
            #if !os(macOS)
            .sheet(isPresented: compactSheetBinding) {
                nativeCompactSheetView
                    .presentationDetents([.medium, .large])
                    .presentationDragIndicator(.visible)
            }
            #endif
        }
    }

    private func edgeHandleView(viewportWidth: CGFloat) -> some View {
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
                .overlay(tabShape.stroke(Color.white.opacity(0.16), lineWidth: 0.75).allowsHitTesting(false))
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
        .pebbleTapAndOptionalDoubleTap(
            doubleTapEnabled: isZoomed,
            onSingleTap: { openDrawer() },
            onDoubleTap: {
                pebbleTriggerDesktopHaptic(.selection)
                onResetZoom()
            }
        )
        .onLongPressGesture(minimumDuration: 0.45) {
            if let onLongPressPill {
                pebbleTriggerDesktopHaptic(.selection)
                onLongPressPill()
            }
        }
        .gesture(
            DragGesture(minimumDistance: 12)
                .onEnded { value in
                    let snapped = PebbleStageEdgeSide.resolvedByDrag(
                        current: edgeSide,
                        translationX: value.translation.width,
                        viewportWidth: viewportWidth
                    )
                    if snapped != edgeSide, let onEdgeSideChange {
                        pebbleTriggerDesktopHaptic(.selection)
                        onEdgeSideChange(snapped)
                        return
                    }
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
        let shape = RoundedRectangle(cornerRadius: 18, style: .continuous)
        return drawerContent(false)
            .frame(width: 320)
            .frame(maxHeight: maxHeight)
            .background(.regularMaterial, in: shape)
            .clipShape(shape)
            .overlay(shape.stroke(Color.primary.opacity(0.12), lineWidth: 0.75).allowsHitTesting(false))
            .shadow(color: .black.opacity(0.24), radius: 18, y: 6)
            .padding(.vertical, 12)
            .padding(edgeSide == .trailing ? .trailing : .leading, 12)
    }

    private var nativeCompactSheetView: some View {
        drawerContent(true)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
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

/// Lightweight auto-fading floating top control pill for touch viewports (iOS & iPadOS).
/// Layout: `[‹ Back] · [● FPS] · [Keyboard] · [⋯ Menu]`.
public struct PebbleStageCompactTopPill: View {
    public let config: PebbleStageCompactTopPillConfig
    public let statusTone: PebbleStageStatusTone
    public let accentColor: Color
    public let inkColor: Color
    public let isDrawerOpen: Bool
    public let onDefaultOpenMenu: () -> Void

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var isDimmed: Bool = false
    @State private var interactionTick: Int = 0

    public static let restingOpacity: Double = 0.45
    public static let alertRestingOpacity: Double = 0.85
    public static let touchMinimumButtonSize: CGFloat = 44
    public static let macButtonSize: CGFloat = 30

    public static var buttonSize: CGFloat {
        #if os(macOS)
        return macButtonSize
        #else
        return touchMinimumButtonSize
        #endif
    }

    public init(
        config: PebbleStageCompactTopPillConfig,
        statusTone: PebbleStageStatusTone = .connected,
        accentColor: Color = Color(red: 0.478, green: 0.667, blue: 0.596),
        inkColor: Color = Color(red: 0.953, green: 0.945, blue: 0.933),
        isDrawerOpen: Bool = false,
        onDefaultOpenMenu: @escaping () -> Void = {}
    ) {
        self.config = config
        self.statusTone = statusTone
        self.accentColor = accentColor
        self.inkColor = inkColor
        self.isDrawerOpen = isDrawerOpen
        self.onDefaultOpenMenu = onDefaultOpenMenu
    }

    private var dotColor: Color {
        switch statusTone {
        case .connected: return accentColor
        case .connecting, .alert: return Color(red: 0.96, green: 0.62, blue: 0.04)
        case .offline: return Color(red: 0.88, green: 0.34, blue: 0.32)
        }
    }

    private var targetOpacity: Double {
        if !isDimmed || isDrawerOpen {
            return 1.0
        }
        switch statusTone {
        case .alert, .offline:
            return Self.alertRestingOpacity
        case .connected, .connecting:
            return Self.restingOpacity
        }
    }

    private var buttonSize: CGFloat {
        Self.buttonSize
    }

    public var body: some View {
        HStack(spacing: 0) {
            Button {
                bumpActivity()
                pebbleTriggerDesktopHaptic(.selection)
                config.onBack()
            } label: {
                Image(systemName: "chevron.backward")
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(inkColor)
                    .frame(width: buttonSize, height: buttonSize)
                    .contentShape(Rectangle())
            }
            .buttonStyle(PebbleInstantButtonStyle())
            .accessibilityLabel(config.backLabel)
            .help(config.backLabel)

            pillDivider

            Button {
                bumpActivity()
                pebbleTriggerDesktopHaptic(.selection)
                if let onOpenMenu = config.onOpenMenu {
                    onOpenMenu()
                } else {
                    onDefaultOpenMenu()
                }
            } label: {
                HStack(spacing: 5) {
                    Circle()
                        .fill(dotColor)
                        .frame(width: 7, height: 7)
                    if let fps = config.fpsText, !fps.isEmpty {
                        Text(fps)
                            .font(.caption2.monospacedDigit().weight(.semibold))
                            .foregroundStyle(inkColor.opacity(0.92))
                            .lineLimit(1)
                    }
                }
                .padding(.horizontal, 8)
                .frame(minWidth: buttonSize, minHeight: buttonSize)
                .contentShape(Rectangle())
            }
            .buttonStyle(PebbleInstantButtonStyle())
            .accessibilityLabel(config.menuLabel)
            .help(config.menuLabel)

            pillDivider

            Button {
                bumpActivity()
                pebbleTriggerDesktopHaptic(.selection)
                config.onToggleKeyboard()
            } label: {
                Image(systemName: "keyboard")
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(config.isKeyboardActive ? accentColor : inkColor)
                    .frame(width: buttonSize, height: buttonSize)
                    .background(
                        Circle()
                            .fill(config.isKeyboardActive ? accentColor.opacity(0.22) : Color.clear)
                            .padding(4)
                    )
                    .contentShape(Rectangle())
            }
            .buttonStyle(PebbleInstantButtonStyle())
            .accessibilityLabel(config.keyboardLabel)
            .help(config.keyboardLabel)

            pillDivider

            Button {
                bumpActivity()
                pebbleTriggerDesktopHaptic(.selection)
                if let onOpenMenu = config.onOpenMenu {
                    onOpenMenu()
                } else {
                    onDefaultOpenMenu()
                }
            } label: {
                Image(systemName: "ellipsis")
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(inkColor)
                    .frame(width: buttonSize, height: buttonSize)
                    .contentShape(Rectangle())
            }
            .buttonStyle(PebbleInstantButtonStyle())
            .accessibilityLabel(config.menuLabel)
            .help(config.menuLabel)
        }
        .padding(.horizontal, 6)
        .padding(.vertical, 2)
        .background(
            Capsule()
                .fill(Color.clear)
                .contentShape(Capsule())
                .onTapGesture {
                    bumpActivity()
                }
        )
        .pebbleStageGlassCapsule()
        .contentShape(Capsule())
        .opacity(targetOpacity)
        .animation(PebbleMotion.resolved(PebbleMotion.view, reduceMotion: reduceMotion), value: targetOpacity)
        .task(id: "\(interactionTick)-\(isDrawerOpen)-\(config.autoFadeDelay)") {
            guard !isDrawerOpen, config.autoFadeDelay > 0 else {
                isDimmed = false
                return
            }
            isDimmed = false
            let nanos = UInt64(max(0.2, config.autoFadeDelay) * 1_000_000_000)
            try? await Task.sleep(nanoseconds: nanos)
            if !Task.isCancelled && !isDrawerOpen {
                isDimmed = true
            }
        }
    }

    private var pillDivider: some View {
        Rectangle()
            .fill(Color.white.opacity(0.16))
            .frame(width: 0.75, height: 16)
            .allowsHitTesting(false)
    }

    private func bumpActivity() {
        isDimmed = false
        interactionTick &+= 1
    }
}

/// 2×2 quick action tile for the Scheme B1 Control Center Drawer/Sheet.
/// Fixed equal height (`standardHeight = 76pt`) keeps tiles with and without subtitles aligned.
public struct PebbleStageDrawerTile: View {
    public static let standardHeight: CGFloat = 76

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
        inkColor: Color = .primary,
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
            VStack(alignment: .leading, spacing: 4) {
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
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 8)
            .frame(maxWidth: .infinity, minHeight: Self.standardHeight, maxHeight: Self.standardHeight, alignment: .topLeading)
            .background(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .fill(active ? accentColor.opacity(0.18) : Color.primary.opacity(0.06))
            )
            .overlay(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .stroke(active ? accentColor.opacity(0.45) : Color.primary.opacity(0.12), lineWidth: 0.75)
                    .allowsHitTesting(false)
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
        inkColor: Color = .primary,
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
                            : (active ? accentColor.opacity(0.14) : Color.primary.opacity(0.05))
                    )
            )
            .overlay(
                RoundedRectangle(cornerRadius: 10, style: .continuous)
                    .stroke(
                        destructive
                            ? Color(red: 0.88, green: 0.34, blue: 0.32).opacity(0.28)
                            : Color.primary.opacity(0.10),
                        lineWidth: 0.75
                    )
                    .allowsHitTesting(false)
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
    ///
    /// - Important: `Capsule` is strictly limited to single-line compact pills (e.g. zoom badge,
    ///   floating top control pill). Never wrap vertically expandable components such as
    ///   `PebbleConnectProgressView` in `pebbleStageGlassCapsule()` — use
    ///   `pebbleStageGlassPanel(cornerRadius:)` instead so expanded states keep a continuous
    ///   rounded-rectangle silhouette and clip internal transitions cleanly.
    @ViewBuilder
    func pebbleStageGlassCapsule() -> some View {
        self
            .background(.ultraThinMaterial, in: Capsule())
            .background(Color(red: 0.07, green: 0.07, blue: 0.08).opacity(0.64), in: Capsule())
            .overlay(Capsule().stroke(Color.white.opacity(0.14), lineWidth: 0.75).allowsHitTesting(false))
            .shadow(color: .black.opacity(0.32), radius: 8, y: 3)
    }

    /// Custom compact dark frosted HUD circle (avoids oversized native Liquid Glass bezels).
    @ViewBuilder
    func pebbleStageGlassCircle() -> some View {
        self
            .background(.ultraThinMaterial, in: Circle())
            .background(Color(red: 0.07, green: 0.07, blue: 0.08).opacity(0.64), in: Circle())
            .overlay(Circle().stroke(Color.white.opacity(0.14), lineWidth: 0.75).allowsHitTesting(false))
            .shadow(color: .black.opacity(0.32), radius: 8, y: 3)
    }

    /// Dark frosted panel surface for the Scheme B1 Control Center Drawer and vertically expandable
    /// HUD cards (such as `PebbleConnectProgressView`).
    ///
    /// Clips child content to the continuous rounded shape before applying the border stroke and
    /// outer shadow so expand/collapse transitions (e.g. `.move(edge: .top)`) remain strictly
    /// inside the panel bounds without clipping the drop shadow.
    @ViewBuilder
    func pebbleStageGlassPanel(cornerRadius: CGFloat = 18) -> some View {
        let shape = RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
        self
            .background(.ultraThinMaterial, in: shape)
            .background(Color(red: 0.08, green: 0.08, blue: 0.09).opacity(0.84), in: shape)
            .clipShape(shape)
            .overlay(shape.stroke(Color.white.opacity(0.14), lineWidth: 0.75).allowsHitTesting(false))
            .shadow(color: .black.opacity(0.42), radius: 18, y: 6)
    }
}

// MARK: - Native Connection Health Core & Pebble Dock (Parity with sdk/web/desktopHealthCore.ts)

public enum DesktopHealthTier: String, Equatable, Sendable {
    case healthy
    case jitter
    case lag
    case reconnecting
}

public enum DesktopHealthMood: String, Equatable, Sendable {
    case idle = ""
    case think
    case wait
    case read
}

public struct DesktopHealthInput: Equatable, Sendable {
    public var connectionState: String
    public var fps: Double
    public var rttMs: Double
    public var deltaDrops: Int
    public var stallGapMs: Double
    public var isIdleFrame: Bool

    public init(
        connectionState: String,
        fps: Double,
        rttMs: Double,
        deltaDrops: Int = 0,
        stallGapMs: Double = 0,
        isIdleFrame: Bool = false
    ) {
        self.connectionState = connectionState
        self.fps = fps
        self.rttMs = rttMs
        self.deltaDrops = deltaDrops
        self.stallGapMs = stallGapMs
        self.isIdleFrame = isIdleFrame
    }
}

public struct DesktopHealthEval: Equatable, Sendable {
    public var tier: DesktopHealthTier
    public var bars: Int
    public var mood: DesktopHealthMood
    public var outline: Bool
    public var waitDot: Bool
    public var autoPop: Bool

    public init(
        tier: DesktopHealthTier,
        bars: Int,
        mood: DesktopHealthMood,
        outline: Bool,
        waitDot: Bool,
        autoPop: Bool
    ) {
        self.tier = tier
        self.bars = bars
        self.mood = mood
        self.outline = outline
        self.waitDot = waitDot
        self.autoPop = autoPop
    }
}

public struct DesktopHealthSample: Equatable, Sendable {
    public var ts: TimeInterval
    public var fps: Double
    public var rttMs: Double
    public var droppedFrames: Int
    public var bitrateKbps: Double

    public init(
        ts: TimeInterval,
        fps: Double,
        rttMs: Double,
        droppedFrames: Int,
        bitrateKbps: Double
    ) {
        self.ts = ts
        self.fps = fps
        self.rttMs = rttMs
        self.droppedFrames = droppedFrames
        self.bitrateKbps = bitrateKbps
    }
}

public struct DesktopHealthSummary: Equatable, Sendable {
    public var avgFps: Int
    public var peakRttMs: Int
    public var totalDrops: Int

    public init(avgFps: Int, peakRttMs: Int, totalDrops: Int) {
        self.avgFps = avgFps
        self.peakRttMs = peakRttMs
        self.totalDrops = totalDrops
    }
}

public struct PebbleDesktopHealthMetrics: Equatable, Sendable {
    public var connectionState: String
    public var fps: Double
    public var rttMs: Double
    public var bitrateKbps: Double
    public var totalDroppedFrames: Int
    public var stallGapMs: Double
    public var codecLabel: String
    public var isIdleFrame: Bool
    public var isLowQuality: Bool

    public init(
        connectionState: String,
        fps: Double = 0,
        rttMs: Double = 0,
        bitrateKbps: Double = 0,
        totalDroppedFrames: Int = 0,
        stallGapMs: Double = 0,
        codecLabel: String = "",
        isIdleFrame: Bool = false,
        isLowQuality: Bool = false
    ) {
        self.connectionState = connectionState
        self.fps = fps
        self.rttMs = rttMs
        self.bitrateKbps = bitrateKbps
        self.totalDroppedFrames = totalDroppedFrames
        self.stallGapMs = stallGapMs
        self.codecLabel = codecLabel
        self.isIdleFrame = isIdleFrame
        self.isLowQuality = isLowQuality
    }
}

public func evaluateDesktopHealth(_ input: DesktopHealthInput) -> DesktopHealthEval {
    let st = input.connectionState.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    let isLive = st == "live" || st == "connected" || st == "streaming" || st == "http" || st == "degraded_polling" || st == "degradedpolling"

    if !isLive {
        let isReconnecting = st == "reconnecting"
        return DesktopHealthEval(
            tier: .reconnecting,
            bars: 0,
            mood: .read,
            outline: true,
            waitDot: false,
            autoPop: isReconnecting
        )
    }

    let fps = max(0, input.fps.isFinite ? input.fps : 0)
    let rttMs = max(0, input.rttMs.isFinite ? input.rttMs : 0)
    let deltaDrops = max(0, input.deltaDrops)
    let stallGapMs = max(0, input.stallGapMs.isFinite ? input.stallGapMs : 0)

    if (!input.isIdleFrame && fps > 0 && fps < 22) || rttMs >= 180 || deltaDrops >= 3 || stallGapMs >= 300 {
        return DesktopHealthEval(
            tier: .lag,
            bars: 1,
            mood: .wait,
            outline: false,
            waitDot: true,
            autoPop: true
        )
    }

    if (!input.isIdleFrame && fps > 0 && fps < 45) || rttMs >= 80 || deltaDrops >= 1 {
        return DesktopHealthEval(
            tier: .jitter,
            bars: 2,
            mood: .think,
            outline: false,
            waitDot: false,
            autoPop: false
        )
    }

    return DesktopHealthEval(
        tier: .healthy,
        bars: 3,
        mood: .idle,
        outline: false,
        waitDot: false,
        autoPop: false
    )
}

public func appendHealthSample(
    _ samples: [DesktopHealthSample],
    next: DesktopHealthSample,
    maxLen: Int = 30
) -> [DesktopHealthSample] {
    let limit = max(1, maxLen)
    var out = samples.count >= limit ? Array(samples.suffix(limit - 1)) : samples
    out.append(next)
    return out
}

public func summarizeHealthSamples(_ samples: [DesktopHealthSample]) -> DesktopHealthSummary {
    guard !samples.isEmpty else {
        return DesktopHealthSummary(avgFps: 0, peakRttMs: 0, totalDrops: 0)
    }
    var fpsSum = 0.0
    var fpsCount = 0
    var peakRtt = 0.0
    var totalDrops = 0
    for s in samples {
        if s.fps > 0 {
            fpsSum += s.fps
            fpsCount += 1
        }
        if s.rttMs > peakRtt {
            peakRtt = s.rttMs
        }
        if s.droppedFrames > 0 {
            totalDrops += s.droppedFrames
        }
    }
    let avgFps = fpsCount > 0 ? Int((fpsSum / Double(fpsCount)).rounded()) : 0
    return DesktopHealthSummary(
        avgFps: avgFps,
        peakRttMs: Int(peakRtt.rounded()),
        totalDrops: totalDrops
    )
}

public struct PebbleHealthCorner: Equatable, Sendable {
    public var ax: Double
    public var ay: Double
    public var vx: Double
    public var vy: Double
    public var bx: Double
    public var by: Double
}

public struct PebbleHealthEyeRect: Equatable, Sendable {
    public var x: Double
    public var y: Double
    public var width: Double
    public var height: Double
    public var rx: Double
    public var cx: Double
    public var cy: Double
    public var lean: Double
}

public struct PebbleHealthFrame: Equatable, Sendable {
    public var corners: [PebbleHealthCorner]
    public var bodyRotDeg: Double
    public var eyes: [PebbleHealthEyeRect]
}

private func healthClamp(_ v: Double, _ lo: Double, _ hi: Double) -> Double {
    max(lo, min(hi, v))
}

private func healthLerp(_ a: Double, _ b: Double, _ t: Double) -> Double {
    a + (b - a) * t
}

private func healthSmoothstep(_ t: Double) -> Double {
    let x = healthClamp(t, 0, 1)
    return x * x * (3 - 2 * x)
}

public func computePebbleHealthFrame(t: Double, mood: DesktopHealthMood) -> PebbleHealthFrame {
    let baseOutline: [(Double, Double)] = [
        (-33.5, 34.2),
        (-34.8, -32.6),
        (33.8, -34.0),
        (34.6, 32.8),
    ]
    let baseCorner = 0.41
    let baseTiltDeg = -8.2
    let baseSide = 1.0

    var tx = 0.0
    var ty = 0.0
    var rot = 0.0
    var sx = 1.0
    var sy = 1.0
    var lx = 0.0
    var ly = 0.0
    var eyeL = 1.0
    var eyeR = 1.0
    var eyeLDy = 0.0
    var eyeRDy = 0.0
    var eyeLeanExtra = 0.0
    var deformKind = 0
    var deformA = 0.0
    var deformB = 0.0

    switch mood {
    case .idle:
        break
    case .think:
        let ph = t * 1.15
        let sway = sin(ph)
        let lift = sin(ph * 0.7 + 0.8)
        tx = sway * 1.1
        ty = -0.9 + lift * 1.4
        rot = baseSide * (5.2 + sway * 3.2)
        sx = 1 - 0.035 * lift
        sy = 1 + 0.035 * lift
        lx = baseSide * (6.2 + sway * 1.6)
        ly = -6.0 + sin(ph * 1.3) * 0.8
        eyeL = 0.82
        eyeR = 0.94
        eyeLDy = -1.1
        eyeRDy = 0.7
        eyeLeanExtra = baseSide * -4.0
        deformKind = 1
        deformA = ph
        deformB = lift
    case .read:
        let lineDur = 1.35
        let u = t.truncatingRemainder(dividingBy: lineDur) / lineDur
        let lineIdx = Int(floor(t / lineDur)) % 3
        let scanX: Double
        let returnPulse: Double
        if u < 0.76 {
            let p = u / 0.76
            scanX = healthLerp(-8.2, 8.2, p + 0.06 * sin(p * Double.pi * 2))
            returnPulse = 0
        } else {
            let p = healthSmoothstep((u - 0.76) / 0.24)
            scanX = healthLerp(8.2, -8.2, p)
            returnPulse = sin(p * Double.pi)
        }
        let eyeS = (1 - 0.55 * returnPulse) * 0.92
        tx = scanX * 0.14
        ty = 1.0 - returnPulse * 0.8
        rot = scanX * 0.36
        sx = 1.025
        sy = 0.975
        lx = scanX
        ly = -0.2 + Double(lineIdx) * 2.0
        eyeL = eyeS
        eyeR = eyeS
        eyeLeanExtra = scanX * 0.45
        deformKind = 2
    case .wait:
        let cyc = 2.3
        let u = t.truncatingRemainder(dividingBy: cyc) / cyc
        var hop = 0.0
        var crouch = 0.0
        var tilt = 0.0
        var eyeOpen = 1.12
        if u < 0.08 {
            crouch = sin((u / 0.08) * Double.pi * 0.5)
        } else if u < 0.24 {
            hop = sin(((u - 0.08) / 0.16) * Double.pi)
        } else if u < 0.38 {
            hop = sin(((u - 0.24) / 0.14) * Double.pi) * 0.72
        } else if u < 0.86 {
            let p = (u - 0.38) / 0.48
            let env = healthSmoothstep(p / 0.18) * (1 - healthSmoothstep((p - 0.82) / 0.18))
            tilt = baseSide * 9.0 * env
            eyeOpen = 1.16 + 0.04 * env
        }
        tx = tilt * 0.1
        ty = crouch * 1.8 - hop * 3.8
        rot = tilt + hop * baseSide * 3.2
        sx = 1 + crouch * 0.065 - hop * 0.045
        sy = 1 - crouch * 0.065 + hop * 0.045
        ly = -1.6 - hop * 1.5
        eyeL = eyeOpen
        eyeR = eyeOpen
        eyeLDy = -tilt * 0.08
        eyeRDy = tilt * 0.08
        eyeLeanExtra = -tilt * 0.3
        deformKind = 6
        deformA = tilt
    }

    let verts: [(Double, Double)] = baseOutline.map { (x, y) in
        var px = x * sx
        var py = y * sy
        if deformKind == 1 {
            let top = healthClamp(-py / 45.0, 0, 1)
            px += sin(deformA + py * 0.05) * 1.3
            py -= top * (1.4 + 0.9 * deformB)
        } else if deformKind == 2 {
            let bot = healthClamp(py / 45.0, 0, 1)
            px *= 1 + 0.025 * bot
            py += bot * 1.0
        } else if deformKind == 6 {
            let top = healthClamp(-py / 45.0, 0, 1)
            px += deformA * 0.14 * top
        }
        return (50.0 + tx + px, 50.0 + ty + py)
    }

    let n = verts.count
    let corners: [PebbleHealthCorner] = (0..<n).map { i in
        let v = verts[i]
        let prev = verts[(i - 1 + n) % n]
        let next = verts[(i + 1) % n]
        return PebbleHealthCorner(
            ax: v.0 + (prev.0 - v.0) * baseCorner,
            ay: v.1 + (prev.1 - v.1) * baseCorner,
            vx: v.0,
            vy: v.1,
            bx: v.0 + (next.0 - v.0) * baseCorner,
            by: v.1 + (next.1 - v.1) * baseCorner
        )
    }

    let blinkPeriod = 4.2
    let bp = t.truncatingRemainder(dividingBy: blinkPeriod) / blinkPeriod
    let blink = (mood != .idle && t > 0 && bp > 0.965)
        ? max(0.12, abs(cos(((bp - 0.965) / 0.035) * Double.pi)))
        : 1.0

    let w = 5.0
    let baseH = 9.5
    let hL = baseH * healthClamp(blink * eyeL, 0.12, 1.25)
    let hR = baseH * healthClamp(blink * eyeR, 0.12, 1.25)
    let gap = 19.0
    let lean = -baseSide * 14.0 + eyeLeanExtra
    let ex = 50.0 + tx + lx
    let ey = 47.0 + ty + ly

    func mkEye(_ cx: Double, _ cy: Double, _ h: Double) -> PebbleHealthEyeRect {
        PebbleHealthEyeRect(
            x: cx - w,
            y: cy - h,
            width: w * 2,
            height: h * 2,
            rx: min(w, h),
            cx: cx,
            cy: cy,
            lean: lean
        )
    }

    return PebbleHealthFrame(
        corners: corners,
        bodyRotDeg: baseTiltDeg + rot,
        eyes: [
            mkEye(ex - gap / 2, ey + eyeLDy, hL),
            mkEye(ex + gap / 2, ey + eyeRDy, hR),
        ]
    )
}

internal struct PebbleHealthMascotView: View {
    let mood: DesktopHealthMood
    let accentColor: Color
    let outline: Bool
    let waitDot: Bool
    let size: CGFloat

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.pebbleStageAnimationsActive) private var animationsActive
    @Environment(\.pebbleStageAnimationInterval) private var stageAnimationInterval
    #if os(macOS)
    @State private var isMacAppActive: Bool = {
        guard let app = NSApp else { return true }
        return app.isActive && !app.isHidden
    }()
    @State private var isMacWindowVisible: Bool = true
    #endif

    private var isAnimationPaused: Bool {
        if stageAnimationInterval == nil {
            return true
        }
        #if os(macOS)
        return PebbleStageActivityPolicy.shouldPauseAnimation(
            scenePhase: scenePhase,
            animationsActive: animationsActive,
            isAppActive: isMacAppActive,
            isWindowVisible: isMacWindowVisible
        )
        #else
        return PebbleStageActivityPolicy.shouldPauseAnimation(
            scenePhase: scenePhase,
            animationsActive: animationsActive
        )
        #endif
    }

    var body: some View {
        ZStack(alignment: .topTrailing) {
            if mood == .idle || reduceMotion || isAnimationPaused {
                mascotCanvas(t: 0)
            } else if let interval = stageAnimationInterval {
                TimelineView(.animation(minimumInterval: interval, paused: isAnimationPaused)) { context in
                    mascotCanvas(t: context.date.timeIntervalSinceReferenceDate.truncatingRemainder(dividingBy: 600))
                }
            }

            if waitDot {
                Circle()
                    .fill(Color(red: 0.878, green: 0.635, blue: 0.227))
                    .frame(width: max(5, size * 0.24), height: max(5, size * 0.24))
                    .overlay(
                        Circle()
                            .stroke(Color(red: 0.122, green: 0.114, blue: 0.106), lineWidth: 1.2)
                            .allowsHitTesting(false)
                    )
                    .offset(x: 1, y: -1)
            }
        }
        .frame(width: size, height: size)
        #if os(macOS)
        .background(
            PebbleMacVisibilityObserver { appActive, windowVisible in
                if isMacAppActive != appActive { isMacAppActive = appActive }
                if isMacWindowVisible != windowVisible { isMacWindowVisible = windowVisible }
            }
            .frame(width: 0, height: 0)
            .allowsHitTesting(false)
        )
        #endif
        .accessibilityHidden(true)
    }

    private func mascotCanvas(t: Double) -> some View {
        Canvas { ctx, canvasSize in
            let frame = computePebbleHealthFrame(t: t, mood: mood)
            let sx = canvasSize.width / 100.0
            let sy = canvasSize.height / 100.0
            let center = CGPoint(x: canvasSize.width * 0.5, y: canvasSize.height * 0.5)

            var bodyPath = Path()
            for (idx, c) in frame.corners.enumerated() {
                let a = CGPoint(x: c.ax * sx, y: c.ay * sy)
                let v = CGPoint(x: c.vx * sx, y: c.vy * sy)
                let b = CGPoint(x: c.bx * sx, y: c.by * sy)
                if idx == 0 {
                    bodyPath.move(to: a)
                } else {
                    bodyPath.addLine(to: a)
                }
                bodyPath.addQuadCurve(to: b, control: v)
            }
            bodyPath.closeSubpath()

            ctx.drawLayer { layer in
                layer.translateBy(x: center.x, y: center.y)
                layer.rotate(by: .degrees(frame.bodyRotDeg))
                layer.translateBy(x: -center.x, y: -center.y)

                if outline {
                    layer.fill(bodyPath, with: .color(accentColor.opacity(0.14)))
                    layer.stroke(
                        bodyPath,
                        with: .color(accentColor.opacity(0.86)),
                        style: StrokeStyle(lineWidth: max(1.4, size * 0.08), lineCap: .round, dash: [3.2, 2.4])
                    )
                } else {
                    layer.fill(bodyPath, with: .color(accentColor))
                }

                let eyeFill = outline
                    ? Color(red: 0.953, green: 0.945, blue: 0.933).opacity(0.82)
                    : Color(red: 0.110, green: 0.078, blue: 0.055).opacity(0.88)

                for eye in frame.eyes {
                    let rect = CGRect(
                        x: eye.x * sx,
                        y: eye.y * sy,
                        width: eye.width * sx,
                        height: eye.height * sy
                    )
                    let cornerRadius = eye.rx * min(sx, sy)
                    let eyePath = Path(roundedRect: rect, cornerRadius: cornerRadius)
                    layer.drawLayer { eyeLayer in
                        let eCenter = CGPoint(x: eye.cx * sx, y: eye.cy * sy)
                        eyeLayer.translateBy(x: eCenter.x, y: eCenter.y)
                        eyeLayer.rotate(by: .degrees(eye.lean))
                        eyeLayer.translateBy(x: -eCenter.x, y: -eCenter.y)
                        eyeLayer.fill(eyePath, with: .color(eyeFill))
                    }
                }
            }
        }
    }
}

private final class PebbleHealthSampleBuffer {
    var latestMetrics: PebbleDesktopHealthMetrics = PebbleDesktopHealthMetrics(connectionState: "connecting")
    var samples: [DesktopHealthSample] = []
    var lastTotalDrops: Int? = nil
}

private extension View {
    /// Attaches a double-tap recognizer ONLY when `doubleTapEnabled` is true so single-tap
    /// fires immediately with zero ~250–300ms double-tap disambiguation lag at 1× zoom.
    @ViewBuilder
    func pebbleTapAndOptionalDoubleTap(
        doubleTapEnabled: Bool,
        onSingleTap: @escaping () -> Void,
        onDoubleTap: @escaping () -> Void
    ) -> some View {
        if doubleTapEnabled {
            self
                .onTapGesture(count: 2, perform: onDoubleTap)
                .onTapGesture(count: 1, perform: onSingleTap)
        } else {
            self
                .onTapGesture(count: 1, perform: onSingleTap)
        }
    }
}

/// Localizable strings for `PebbleDesktopHealthDock` status titles, causes, labels, and action buttons.
public struct PebbleDesktopHealthDockStrings: Equatable, Sendable {
    public var smoothTitle: String
    public var jitterTitle: String
    public var lagTitle: String
    public var reconnectingTitle: String
    public var reconnectingCause: String
    public var lagHighRttCauseFormat: String
    public var lagLowFpsCauseFormat: String
    public var lagGenericCause: String
    public var jitterHighRttCauseFormat: String
    public var jitterGenericCause: String
    public var healthyCause: String
    public var retryButton: String
    public var inspectButton: String
    public var dismissAlertLabel: String
    public var closeDiagnosticsLabel: String
    public var liveTelemetryFallback: String
    public var fpsMetricLabel: String
    public var latencyMetricLabel: String
    public var bitrateMetricLabel: String
    public var drops30sMetricLabel: String
    public var trend30sLabel: String
    public var trendSummaryFormat: String
    public var lowerQualityButton: String
    public var reconnectButton: String
    public var refreshButton: String

    public init(
        smoothTitle: String = "Smooth",
        jitterTitle: String = "Slight jitter",
        lagTitle: String = "Connection lag",
        reconnectingTitle: String = "Reconnecting",
        reconnectingCause: String = "Stream interrupted — trying to restore the session.",
        lagHighRttCauseFormat: String = "High network latency ({rtt} ms).",
        lagLowFpsCauseFormat: String = "Frame rate dropped to {fps} fps.",
        lagGenericCause: String = "Recent packet loss or frame stalls detected.",
        jitterHighRttCauseFormat: String = "Network latency fluctuating around {rtt} ms.",
        jitterGenericCause: String = "Minor frame pacing variance detected.",
        healthyCause: String = "Connection is steady with low latency.",
        retryButton: String = "Retry",
        inspectButton: String = "Inspect",
        dismissAlertLabel: String = "Dismiss alert",
        closeDiagnosticsLabel: String = "Close diagnostics",
        liveTelemetryFallback: String = "Live telemetry",
        fpsMetricLabel: String = "FPS",
        latencyMetricLabel: String = "Latency",
        bitrateMetricLabel: String = "Bitrate",
        drops30sMetricLabel: String = "30s Drops",
        trend30sLabel: String = "30s FPS trend",
        trendSummaryFormat: String = "Avg {avgFps} fps · Peak {peakRtt} ms",
        lowerQualityButton: String = "Lower quality",
        reconnectButton: String = "Reconnect",
        refreshButton: String = "Refresh"
    ) {
        self.smoothTitle = smoothTitle
        self.jitterTitle = jitterTitle
        self.lagTitle = lagTitle
        self.reconnectingTitle = reconnectingTitle
        self.reconnectingCause = reconnectingCause
        self.lagHighRttCauseFormat = lagHighRttCauseFormat
        self.lagLowFpsCauseFormat = lagLowFpsCauseFormat
        self.lagGenericCause = lagGenericCause
        self.jitterHighRttCauseFormat = jitterHighRttCauseFormat
        self.jitterGenericCause = jitterGenericCause
        self.healthyCause = healthyCause
        self.retryButton = retryButton
        self.inspectButton = inspectButton
        self.dismissAlertLabel = dismissAlertLabel
        self.closeDiagnosticsLabel = closeDiagnosticsLabel
        self.liveTelemetryFallback = liveTelemetryFallback
        self.fpsMetricLabel = fpsMetricLabel
        self.latencyMetricLabel = latencyMetricLabel
        self.bitrateMetricLabel = bitrateMetricLabel
        self.drops30sMetricLabel = drops30sMetricLabel
        self.trend30sLabel = trend30sLabel
        self.trendSummaryFormat = trendSummaryFormat
        self.lowerQualityButton = lowerQualityButton
        self.reconnectButton = reconnectButton
        self.refreshButton = refreshButton
    }

    public static let `default` = PebbleDesktopHealthDockStrings()

    /// Canonical i18n keys matching the shared Pebble ecosystem catalog.
    public enum I18nKeys {
        public static let smoothTitle = "deskHealthSmoothTitle"
        public static let jitterTitle = "deskHealthJitterTitle"
        public static let lagTitle = "deskHealthLagTitle"
        public static let reconnectingTitle = "deskHealthReconnectingTitle"
        public static let reconnectingCause = "deskHealthReconnectingCause"
        public static let lagHighRttCauseFormat = "deskHealthLagHighRttCause"
        public static let lagLowFpsCauseFormat = "deskHealthLagLowFpsCause"
        public static let lagGenericCause = "deskHealthLagCause"
        public static let jitterHighRttCauseFormat = "deskHealthJitterHighRttCause"
        public static let jitterGenericCause = "deskHealthJitterCause"
        public static let healthyCause = "deskHealthSmoothCause"
        public static let retryButton = "deskHealthRetryBtn"
        public static let inspectButton = "deskHealthInspectBtn"
        public static let dismissAlertLabel = "deskHealthDismissLabel"
        public static let closeDiagnosticsLabel = "close"
        public static let liveTelemetryFallback = "deskHealthLiveFallback"
        public static let fpsMetricLabel = "deskHealthFps"
        public static let latencyMetricLabel = "deskHealthLatency"
        public static let bitrateMetricLabel = "deskHealthBitrate"
        public static let drops30sMetricLabel = "deskHealthDrops30s"
        public static let trend30sLabel = "deskHealthTrend30s"
        public static let trendSummaryFormat = "deskHealthTrendSummary"
        public static let lowerQualityButton = "deskHealthLowerQualityBtn"
        public static let reconnectButton = "deskHealthReconnectNowBtn"
        public static let refreshButton = "deskHealthRefreshBtn"
    }

    /// Builds localized health dock strings from a `(key, defaultValue)` lookup closure.
    public static func localized(_ localize: (String, String) -> String) -> PebbleDesktopHealthDockStrings {
        let fallback = Self.default
        return PebbleDesktopHealthDockStrings(
            smoothTitle: localize(I18nKeys.smoothTitle, fallback.smoothTitle),
            jitterTitle: localize(I18nKeys.jitterTitle, fallback.jitterTitle),
            lagTitle: localize(I18nKeys.lagTitle, fallback.lagTitle),
            reconnectingTitle: localize(I18nKeys.reconnectingTitle, fallback.reconnectingTitle),
            reconnectingCause: localize(I18nKeys.reconnectingCause, fallback.reconnectingCause),
            lagHighRttCauseFormat: localize(I18nKeys.lagHighRttCauseFormat, fallback.lagHighRttCauseFormat),
            lagLowFpsCauseFormat: localize(I18nKeys.lagLowFpsCauseFormat, fallback.lagLowFpsCauseFormat),
            lagGenericCause: localize(I18nKeys.lagGenericCause, fallback.lagGenericCause),
            jitterHighRttCauseFormat: localize(I18nKeys.jitterHighRttCauseFormat, fallback.jitterHighRttCauseFormat),
            jitterGenericCause: localize(I18nKeys.jitterGenericCause, fallback.jitterGenericCause),
            healthyCause: localize(I18nKeys.healthyCause, fallback.healthyCause),
            retryButton: localize(I18nKeys.retryButton, fallback.retryButton),
            inspectButton: localize(I18nKeys.inspectButton, fallback.inspectButton),
            dismissAlertLabel: localize(I18nKeys.dismissAlertLabel, fallback.dismissAlertLabel),
            closeDiagnosticsLabel: localize(I18nKeys.closeDiagnosticsLabel, fallback.closeDiagnosticsLabel),
            liveTelemetryFallback: localize(I18nKeys.liveTelemetryFallback, fallback.liveTelemetryFallback),
            fpsMetricLabel: localize(I18nKeys.fpsMetricLabel, fallback.fpsMetricLabel),
            latencyMetricLabel: localize(I18nKeys.latencyMetricLabel, fallback.latencyMetricLabel),
            bitrateMetricLabel: localize(I18nKeys.bitrateMetricLabel, fallback.bitrateMetricLabel),
            drops30sMetricLabel: localize(I18nKeys.drops30sMetricLabel, fallback.drops30sMetricLabel),
            trend30sLabel: localize(I18nKeys.trend30sLabel, fallback.trend30sLabel),
            trendSummaryFormat: localize(I18nKeys.trendSummaryFormat, fallback.trendSummaryFormat),
            lowerQualityButton: localize(I18nKeys.lowerQualityButton, fallback.lowerQualityButton),
            reconnectButton: localize(I18nKeys.reconnectButton, fallback.reconnectButton),
            refreshButton: localize(I18nKeys.refreshButton, fallback.refreshButton)
        )
    }
}

/// Native SwiftUI Connection Health Dock:
/// Peeking Pebble mascot stacked ABOVE a 3-bar vertical signal sliver on the stage edge,
/// auto-popping restrained warm-charcoal capsule on lag/reconnecting, and 1-tap 30s diagnostics popover.
public struct PebbleDesktopHealthDock: View {
    public let edgeSide: PebbleStageEdgeSide
    public let accentColor: Color
    public let inkColor: Color
    public let openControlsLabel: String
    public let strings: PebbleDesktopHealthDockStrings
    public let metricsProvider: () -> PebbleDesktopHealthMetrics
    public let onOpenControlCenter: () -> Void
    public let onLowerQuality: (() -> Void)?
    public let onRefreshStream: (() -> Void)?
    public let containerWidth: CGFloat
    public let isZoomed: Bool
    public let onResetZoom: (() -> Void)?
    public let onEdgeSideChange: ((PebbleStageEdgeSide) -> Void)?
    public let onLongPressPill: (() -> Void)?

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.pebbleStageAnimationsActive) private var animationsActive
    #if os(macOS)
    @State private var isMacAppActive: Bool = {
        guard let app = NSApp else { return true }
        return app.isActive && !app.isHidden
    }()
    @State private var isMacWindowVisible: Bool = true
    #endif
    @State private var metrics: PebbleDesktopHealthMetrics = PebbleDesktopHealthMetrics(connectionState: "connecting")
    @State private var healthEval: DesktopHealthEval = DesktopHealthEval(
        tier: .reconnecting, bars: 0, mood: .read, outline: true, waitDot: false, autoPop: false
    )
    @State private var samples: [DesktopHealthSample] = []
    @State private var sampleBuffer = PebbleHealthSampleBuffer()
    @State private var isHovered: Bool = false
    @State private var isPopoverOpen: Bool = false
    @State private var dismissedTier: DesktopHealthTier? = nil

    private let surfaceColor = Color(red: 0.122, green: 0.114, blue: 0.106)
    private let warnColor = Color(red: 0.878, green: 0.635, blue: 0.227)
    private let lagColor = Color(red: 0.769, green: 0.376, blue: 0.369)

    public init(
        edgeSide: PebbleStageEdgeSide = .trailing,
        accentColor: Color = Color(red: 0.478, green: 0.667, blue: 0.596),
        inkColor: Color = Color(red: 0.953, green: 0.945, blue: 0.933),
        openControlsLabel: String = "Open Controls",
        strings: PebbleDesktopHealthDockStrings = .default,
        metricsProvider: @escaping () -> PebbleDesktopHealthMetrics,
        onOpenControlCenter: @escaping () -> Void,
        onLowerQuality: (() -> Void)? = nil,
        onRefreshStream: (() -> Void)? = nil,
        containerWidth: CGFloat = 600,
        isZoomed: Bool = false,
        onResetZoom: (() -> Void)? = nil,
        onEdgeSideChange: ((PebbleStageEdgeSide) -> Void)? = nil,
        onLongPressPill: (() -> Void)? = nil
    ) {
        self.edgeSide = edgeSide
        self.accentColor = accentColor
        self.inkColor = inkColor
        self.openControlsLabel = openControlsLabel
        self.strings = strings
        self.metricsProvider = metricsProvider
        self.onOpenControlCenter = onOpenControlCenter
        self.onLowerQuality = onLowerQuality
        self.onRefreshStream = onRefreshStream
        self.containerWidth = containerWidth
        self.isZoomed = isZoomed
        self.onResetZoom = onResetZoom
        self.onEdgeSideChange = onEdgeSideChange
        self.onLongPressPill = onLongPressPill
    }

    private var tierColor: Color {
        switch healthEval.tier {
        case .healthy: return accentColor
        case .jitter: return warnColor
        case .lag: return lagColor
        case .reconnecting: return warnColor
        }
    }

    private var statusTitle: String {
        switch healthEval.tier {
        case .healthy: return strings.smoothTitle
        case .jitter: return strings.jitterTitle
        case .lag: return strings.lagTitle
        case .reconnecting: return strings.reconnectingTitle
        }
    }

    private var causeText: String {
        switch healthEval.tier {
        case .reconnecting:
            return strings.reconnectingCause
        case .lag:
            if metrics.rttMs >= 180 {
                return strings.lagHighRttCauseFormat
                    .replacingOccurrences(of: "{rtt}", with: "\(Int(metrics.rttMs.rounded()))")
            }
            if metrics.fps > 0 && metrics.fps < 22 {
                return strings.lagLowFpsCauseFormat
                    .replacingOccurrences(of: "{fps}", with: "\(Int(metrics.fps.rounded()))")
            }
            return strings.lagGenericCause
        case .jitter:
            if metrics.rttMs >= 80 {
                return strings.jitterHighRttCauseFormat
                    .replacingOccurrences(of: "{rtt}", with: "\(Int(metrics.rttMs.rounded()))")
            }
            return strings.jitterGenericCause
        case .healthy:
            let codecPart = metrics.codecLabel.isEmpty ? "" : "\(metrics.codecLabel) · "
            return "\(codecPart)\(strings.healthyCause)"
        }
    }

    private var compactMetricLine: String {
        let fpsText = metrics.fps > 0 ? "\(Int(metrics.fps.rounded())) fps" : "-- fps"
        let rttText = metrics.rttMs > 0 ? "\(Int(metrics.rttMs.rounded())) ms" : "-- ms"
        return "\(fpsText) · \(rttText)"
    }

    private var shouldShowAutoCapsule: Bool {
        healthEval.autoPop && dismissedTier != healthEval.tier && !isPopoverOpen
    }

    private var isSamplingActive: Bool {
        #if os(macOS)
        return !PebbleStageActivityPolicy.shouldPauseAnimation(
            scenePhase: scenePhase,
            animationsActive: animationsActive,
            isAppActive: isMacAppActive,
            isWindowVisible: isMacWindowVisible
        )
        #else
        return !PebbleStageActivityPolicy.shouldPauseAnimation(
            scenePhase: scenePhase,
            animationsActive: animationsActive
        )
        #endif
    }

    public var body: some View {
        let isTrailing = edgeSide == .trailing
        HStack(alignment: .center, spacing: 8) {
            if isTrailing {
                if isPopoverOpen {
                    diagnosticsPopover
                        .transition(.scale(scale: 0.94, anchor: .trailing).combined(with: .opacity))
                } else if shouldShowAutoCapsule {
                    autoAlertCapsule
                        .transition(.move(edge: .trailing).combined(with: .opacity))
                } else if isHovered {
                    hoverPeekPill
                        .transition(.opacity)
                }
                edgeAnchorView
            } else {
                edgeAnchorView
                if isPopoverOpen {
                    diagnosticsPopover
                        .transition(.scale(scale: 0.94, anchor: .leading).combined(with: .opacity))
                } else if shouldShowAutoCapsule {
                    autoAlertCapsule
                        .transition(.move(edge: .leading).combined(with: .opacity))
                } else if isHovered {
                    hoverPeekPill
                        .transition(.opacity)
                }
            }
        }
        .animation(PebbleMotion.resolved(PebbleMotion.panel, reduceMotion: reduceMotion), value: isPopoverOpen)
        .animation(PebbleMotion.resolved(PebbleMotion.view, reduceMotion: reduceMotion), value: shouldShowAutoCapsule)
        .animation(PebbleMotion.resolved(PebbleMotion.fast, reduceMotion: reduceMotion), value: isHovered)
        .onChange(of: isPopoverOpen) { _, open in
            if open {
                metrics = sampleBuffer.latestMetrics
                samples = sampleBuffer.samples
            }
        }
        .onChange(of: isHovered) { _, hovering in
            if hovering {
                metrics = sampleBuffer.latestMetrics
            }
        }
        #if os(macOS)
        .background(
            PebbleMacVisibilityObserver { appActive, windowVisible in
                if isMacAppActive != appActive { isMacAppActive = appActive }
                if isMacWindowVisible != windowVisible { isMacWindowVisible = windowVisible }
            }
            .frame(width: 0, height: 0)
            .allowsHitTesting(false)
        )
        #endif
        .task(id: isSamplingActive) {
            guard isSamplingActive else { return }
            await sampleLoop()
        }
    }

    private var edgeAnchorView: some View {
        let isTrailing = edgeSide == .trailing
        let barHeights: [CGFloat] = [12, 10, 8]

        return VStack(alignment: isTrailing ? .trailing : .leading, spacing: 4) {
            PebbleHealthMascotView(
                mood: healthEval.mood,
                accentColor: healthEval.tier == .healthy ? accentColor : tierColor,
                outline: healthEval.outline,
                waitDot: healthEval.waitDot,
                size: 22
            )
            .padding(isTrailing ? .trailing : .leading, 2)

            VStack(spacing: 3) {
                ForEach(0..<3, id: \.self) { idx in
                    let active = idx < healthEval.bars
                    let barShape = UnevenRoundedRectangle(
                        topLeadingRadius: isTrailing ? 2 : 0,
                        bottomLeadingRadius: isTrailing ? 2 : 0,
                        bottomTrailingRadius: isTrailing ? 0 : 2,
                        topTrailingRadius: isTrailing ? 0 : 2,
                        style: .continuous
                    )
                    barShape
                        .fill(active ? tierColor : inkColor.opacity(0.18))
                        .frame(width: 3, height: barHeights[idx])
                }
            }
        }
        .frame(width: 30, height: 84, alignment: isTrailing ? .trailing : .leading)
        .contentShape(Rectangle())
        .onHover { hovering in
            isHovered = hovering
        }
        .pebbleTapAndOptionalDoubleTap(
            doubleTapEnabled: isZoomed && onResetZoom != nil,
            onSingleTap: {
                pebbleTriggerDesktopHaptic(.selection)
                isPopoverOpen = false
                onOpenControlCenter()
            },
            onDoubleTap: {
                pebbleTriggerDesktopHaptic(.selection)
                onResetZoom?()
            }
        )
        .onLongPressGesture(minimumDuration: 0.45) {
            if let onLongPressPill {
                pebbleTriggerDesktopHaptic(.selection)
                isPopoverOpen = false
                onLongPressPill()
            }
        }
        .gesture(
            DragGesture(minimumDistance: 12)
                .onEnded { value in
                    let snapped = PebbleStageEdgeSide.resolvedByDrag(
                        current: edgeSide,
                        translationX: value.translation.width,
                        viewportWidth: containerWidth
                    )
                    if snapped != edgeSide, let onEdgeSideChange {
                        pebbleTriggerDesktopHaptic(.selection)
                        isPopoverOpen = false
                        onEdgeSideChange(snapped)
                        return
                    }
                    let inward = isTrailing ? -value.translation.width : value.translation.width
                    if inward > 18 {
                        isPopoverOpen = false
                        onOpenControlCenter()
                    }
                }
        )
        .accessibilityElement(children: .ignore)
        .accessibilityAddTraits(.isButton)
        .accessibilityLabel("\(statusTitle), \(compactMetricLine)")
        .help("\(statusTitle) · \(compactMetricLine)")
    }

    private var hoverPeekPill: some View {
        HStack(spacing: 6) {
            Circle()
                .fill(tierColor)
                .frame(width: 6, height: 6)
            Text(compactMetricLine)
                .font(.caption.monospaced().weight(.medium))
                .foregroundStyle(inkColor)
                .lineLimit(1)
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 6)
        .background(surfaceColor.opacity(0.92), in: Capsule())
        .shadow(color: .black.opacity(0.32), radius: 10, y: 3)
        .allowsHitTesting(false)
    }

    private var autoAlertCapsule: some View {
        HStack(spacing: 8) {
            PebbleHealthMascotView(
                mood: healthEval.mood,
                accentColor: tierColor,
                outline: healthEval.outline,
                waitDot: healthEval.waitDot,
                size: 20
            )
            VStack(alignment: .leading, spacing: 1) {
                Text(statusTitle)
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(inkColor)
                    .lineLimit(1)
                Text(compactMetricLine)
                    .font(.caption2.monospaced())
                    .foregroundStyle(inkColor.opacity(0.70))
                    .lineLimit(1)
            }
            if healthEval.tier == .reconnecting, let onRefreshStream {
                Button(strings.retryButton) {
                    pebbleTriggerDesktopHaptic(.selection)
                    onRefreshStream()
                }
                .font(.caption.weight(.semibold))
                .foregroundStyle(surfaceColor)
                .padding(.horizontal, 10)
                .padding(.vertical, 6)
                .frame(minHeight: interactiveTargetMinSize)
                .background(tierColor, in: Capsule())
                .contentShape(Capsule())
                .buttonStyle(PebbleInstantButtonStyle())
            } else {
                Button(strings.inspectButton) {
                    pebbleTriggerDesktopHaptic(.selection)
                    isPopoverOpen = true
                }
                .font(.caption.weight(.semibold))
                .foregroundStyle(inkColor)
                .padding(.horizontal, 10)
                .padding(.vertical, 6)
                .frame(minHeight: interactiveTargetMinSize)
                .background(inkColor.opacity(0.14), in: Capsule())
                .contentShape(Capsule())
                .buttonStyle(PebbleInstantButtonStyle())
            }
            Button {
                pebbleTriggerDesktopHaptic(.selection)
                dismissedTier = healthEval.tier
            } label: {
                Image(systemName: "xmark")
                    .font(.caption2.weight(.semibold))
                    .foregroundStyle(inkColor.opacity(0.66))
                    .frame(minWidth: interactiveTargetMinSize, minHeight: interactiveTargetMinSize)
                    .contentShape(Circle())
            }
            .buttonStyle(PebbleInstantButtonStyle())
            .accessibilityLabel(strings.dismissAlertLabel)
            .help(strings.dismissAlertLabel)
        }
        .padding(.leading, 10)
        .padding(.trailing, 6)
        .padding(.vertical, 7)
        .background(surfaceColor.opacity(0.95), in: Capsule())
        .shadow(color: .black.opacity(0.38), radius: 14, y: 4)
    }

    private var interactiveTargetMinSize: CGFloat {
        #if os(macOS)
        return 28
        #else
        return 44
        #endif
    }

    private var diagnosticsPopover: some View {
        let summary = summarizeHealthSamples(samples)
        let bitrateLabel: String = {
            if metrics.bitrateKbps >= 1000 {
                return String(format: "%.1fM", metrics.bitrateKbps / 1000.0)
            }
            return metrics.bitrateKbps > 0 ? "\(Int(metrics.bitrateKbps.rounded()))k" : "--"
        }()

        return VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                PebbleHealthMascotView(
                    mood: healthEval.mood,
                    accentColor: healthEval.tier == .healthy ? accentColor : tierColor,
                    outline: healthEval.outline,
                    waitDot: healthEval.waitDot,
                    size: 22
                )
                VStack(alignment: .leading, spacing: 1) {
                    Text(statusTitle)
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(inkColor)
                        .lineLimit(1)
                    Text(metrics.codecLabel.isEmpty ? strings.liveTelemetryFallback : metrics.codecLabel)
                        .font(.caption2)
                        .foregroundStyle(inkColor.opacity(0.60))
                        .lineLimit(1)
                }
                Spacer(minLength: 4)
                Button {
                    pebbleTriggerDesktopHaptic(.selection)
                    isPopoverOpen = false
                } label: {
                    Image(systemName: "xmark")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(inkColor.opacity(0.68))
                        .frame(minWidth: interactiveTargetMinSize, minHeight: interactiveTargetMinSize)
                        .contentShape(Circle())
                }
                .buttonStyle(PebbleInstantButtonStyle())
                .accessibilityLabel(strings.closeDiagnosticsLabel)
                .help(strings.closeDiagnosticsLabel)
            }

            HStack(spacing: 0) {
                metricCell(
                    label: strings.fpsMetricLabel,
                    value: metrics.fps > 0 ? "\(Int(metrics.fps.rounded()))" : "--",
                    tint: tierColor
                )
                metricCell(
                    label: strings.latencyMetricLabel,
                    value: metrics.rttMs > 0 ? "\(Int(metrics.rttMs.rounded()))ms" : "--",
                    tint: inkColor
                )
                metricCell(
                    label: strings.bitrateMetricLabel,
                    value: bitrateLabel,
                    tint: inkColor
                )
                metricCell(
                    label: strings.drops30sMetricLabel,
                    value: "\(summary.totalDrops)",
                    tint: summary.totalDrops > 0 ? warnColor : inkColor
                )
            }

            VStack(alignment: .leading, spacing: 4) {
                HStack {
                    Text(strings.trend30sLabel)
                        .font(.caption2)
                        .foregroundStyle(inkColor.opacity(0.55))
                    Spacer(minLength: 4)
                    Text(
                        strings.trendSummaryFormat
                            .replacingOccurrences(of: "{avgFps}", with: "\(summary.avgFps)")
                            .replacingOccurrences(of: "{peakRtt}", with: "\(summary.peakRttMs)")
                    )
                        .font(.caption2.monospaced())
                        .foregroundStyle(inkColor.opacity(0.55))
                        .lineLimit(1)
                }
                sparklineView
                    .frame(height: 36)
            }

            Text(causeText)
                .font(.caption)
                .foregroundStyle(inkColor.opacity(0.76))
                .fixedSize(horizontal: false, vertical: true)

            if (!metrics.isLowQuality && onLowerQuality != nil) || onRefreshStream != nil {
                HStack(spacing: 8) {
                    if !metrics.isLowQuality, let onLowerQuality {
                        Button(strings.lowerQualityButton) {
                            pebbleTriggerDesktopHaptic(.selection)
                            onLowerQuality()
                        }
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(inkColor)
                        .frame(maxWidth: .infinity, minHeight: max(30, interactiveTargetMinSize))
                        .background(inkColor.opacity(0.10), in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                        .buttonStyle(PebbleInstantButtonStyle())
                    }
                    if let onRefreshStream {
                        Button(healthEval.tier == .reconnecting ? strings.reconnectButton : strings.refreshButton) {
                            pebbleTriggerDesktopHaptic(.selection)
                            onRefreshStream()
                        }
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(surfaceColor)
                        .frame(maxWidth: .infinity, minHeight: max(30, interactiveTargetMinSize))
                        .background(tierColor, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                        .buttonStyle(PebbleInstantButtonStyle())
                    }
                }
            }

            Button {
                pebbleTriggerDesktopHaptic(.selection)
                isPopoverOpen = false
                onOpenControlCenter()
            } label: {
                HStack(spacing: 4) {
                    Text(openControlsLabel)
                        .font(.caption.weight(.medium))
                    Spacer(minLength: 0)
                    Image(systemName: "arrow.right")
                        .font(.caption2.weight(.semibold))
                        .accessibilityHidden(true)
                }
                .foregroundStyle(accentColor)
                .padding(.top, 2)
                .contentShape(Rectangle())
            }
            .buttonStyle(PebbleInstantButtonStyle())
        }
        .padding(14)
        .frame(width: 272)
        .background(
            RoundedRectangle(cornerRadius: 16, style: .continuous)
                .fill(surfaceColor.opacity(0.96))
        )
        .shadow(color: .black.opacity(0.45), radius: 20, y: 6)
    }

    private func metricCell(label: String, value: String, tint: Color) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(label)
                .font(.caption2)
                .foregroundStyle(inkColor.opacity(0.55))
                .lineLimit(1)
            Text(value)
                .font(.footnote.monospaced().weight(.semibold))
                .foregroundStyle(tint)
                .lineLimit(1)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var sparklineView: some View {
        Canvas { ctx, size in
            guard samples.count >= 2 else {
                var flat = Path()
                flat.move(to: CGPoint(x: 0, y: size.height * 0.5))
                flat.addLine(to: CGPoint(x: size.width, y: size.height * 0.5))
                ctx.stroke(flat, with: .color(inkColor.opacity(0.18)), lineWidth: 1.2)
                return
            }

            let maxFps = max(60.0, samples.map(\.fps).max() ?? 60.0)
            let stepX = size.width / CGFloat(max(1, samples.count - 1))
            var linePath = Path()
            var fillPath = Path()

            for (idx, s) in samples.enumerated() {
                let x = CGFloat(idx) * stepX
                let ratio = healthClamp(s.fps / maxFps, 0, 1)
                let y = size.height - CGFloat(ratio) * (size.height - 4) - 2
                let pt = CGPoint(x: x, y: y)
                if idx == 0 {
                    linePath.move(to: pt)
                    fillPath.move(to: CGPoint(x: x, y: size.height))
                    fillPath.addLine(to: pt)
                } else {
                    linePath.addLine(to: pt)
                    fillPath.addLine(to: pt)
                }
            }
            fillPath.addLine(to: CGPoint(x: size.width, y: size.height))
            fillPath.closeSubpath()

            ctx.fill(fillPath, with: .color(tierColor.opacity(0.16)))
            ctx.stroke(
                linePath,
                with: .color(tierColor),
                style: StrokeStyle(lineWidth: 1.6, lineCap: .round, lineJoin: .round)
            )
        }
    }

    @MainActor
    private func sampleLoop() async {
        while !Task.isCancelled {
            let next = metricsProvider()
            let deltaDrops: Int
            if let prev = sampleBuffer.lastTotalDrops {
                deltaDrops = max(0, next.totalDroppedFrames - prev)
            } else {
                deltaDrops = 0
            }
            sampleBuffer.lastTotalDrops = next.totalDroppedFrames

            let evaluated = evaluateDesktopHealth(
                DesktopHealthInput(
                    connectionState: next.connectionState,
                    fps: next.fps,
                    rttMs: next.rttMs,
                    deltaDrops: deltaDrops,
                    stallGapMs: next.stallGapMs,
                    isIdleFrame: next.isIdleFrame
                )
            )

            sampleBuffer.latestMetrics = next
            sampleBuffer.samples = appendHealthSample(
                sampleBuffer.samples,
                next: DesktopHealthSample(
                    ts: Date().timeIntervalSince1970,
                    fps: next.fps,
                    rttMs: next.rttMs,
                    droppedFrames: deltaDrops,
                    bitrateKbps: next.bitrateKbps
                ),
                maxLen: 30
            )

            let evalChanged = evaluated != healthEval
            if evalChanged {
                healthEval = evaluated
            }
            if !evaluated.autoPop && dismissedTier != nil {
                dismissedTier = nil
            }
            let wantsLiveMetrics = isPopoverOpen || isHovered || (evaluated.autoPop && dismissedTier != evaluated.tier) || evalChanged
            if wantsLiveMetrics {
                metrics = next
                if isPopoverOpen {
                    samples = sampleBuffer.samples
                }
            }

            try? await Task.sleep(nanoseconds: 1_000_000_000)
        }
    }
}
