// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/DesktopCursorAndViewport.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-apple-mesh.sh to update.

import Foundation
import CoreGraphics
#if os(macOS) // nativecheck:allow
import AppKit
#endif

// MARK: - Safe macOS Cursor Controller

#if os(macOS) // nativecheck:allow
/// Balanced macOS cursor controller for remote desktop canvases.
/// Tracks `isPointerInside` and a balanced `isRemoteCursorHidden` flag so `.hidden` hides cleanly
/// without ever leaking unbalanced `NSCursor.hide()` calls, and restores `.arrow` on `mouseExited`/`deinit`.
@MainActor
public final class DesktopSafeCursorController {
    public private(set) var isPointerInside: Bool = false
    public private(set) var isRemoteCursorHidden: Bool = false
    public private(set) var currentShape: DesktopCursorShape = .arrow

    public var isInputActive: Bool = true {
        didSet {
            guard oldValue != isInputActive else { return }
            applyCurrentCursor()
        }
    }

    public var isViewHidden: Bool = false {
        didSet {
            guard oldValue != isViewHidden else { return }
            applyCurrentCursor()
        }
    }

    public var isRelativeMouseMode: Bool = false {
        didSet {
            guard oldValue != isRelativeMouseMode else { return }
            applyCurrentCursor()
        }
    }

    private let hideCursor: () -> Void
    private let unhideCursor: () -> Void
    private let setCursor: (NSCursor) -> Void

    public init(
        hideCursor: @escaping () -> Void = { NSCursor.hide() },
        unhideCursor: @escaping () -> Void = { NSCursor.unhide() },
        setCursor: @escaping (NSCursor) -> Void = { $0.set() }
    ) {
        self.hideCursor = hideCursor
        self.unhideCursor = unhideCursor
        self.setCursor = setCursor
    }

    deinit {
        if isRemoteCursorHidden {
            unhideCursor()
        }
        if isPointerInside {
            setCursor(.arrow)
        }
    }

    public static func nsCursor(for shape: DesktopCursorShape) -> NSCursor? {
        switch shape {
        case .arrow: return .arrow
        case .iBeam: return .iBeam
        case .pointingHand: return .pointingHand
        case .crosshair: return .crosshair
        case .openHand: return .openHand
        case .closedHand: return .closedHand
        case .resizeLeftRight: return .resizeLeftRight
        case .resizeUpDown: return .resizeUpDown
        case .notAllowed: return .operationNotAllowed
        case .hidden: return nil
        }
    }

    public func updateShape(_ shape: DesktopCursorShape) {
        guard currentShape != shape else { return }
        currentShape = shape
        applyCurrentCursor()
    }

    public func mouseEntered() {
        isPointerInside = true
        applyCurrentCursor()
    }

    public func mouseExited() {
        isPointerInside = false
        setRemoteCursorHidden(false)
        setCursor(.arrow)
    }

    public func cursorUpdate(with event: NSEvent? = nil) {
        _ = event
        applyCurrentCursor()
    }

    /// Registers the active cursor rect on `view` during `NSView.resetCursorRects()`.
    public func resetCursorRects(in view: NSView) {
        guard isInputActive, !isViewHidden, !isRelativeMouseMode,
              let cursor = Self.nsCursor(for: currentShape) else {
            return
        }
        view.addCursorRect(view.bounds, cursor: cursor)
    }

    /// Safely unhides any hidden remote cursor and resets pointer-inside tracking.
    public func reset() {
        let wasInside = isPointerInside
        isPointerInside = false
        setRemoteCursorHidden(false)
        if wasInside {
            setCursor(.arrow)
        }
    }

    private func setRemoteCursorHidden(_ hide: Bool) {
        if hide && !isRemoteCursorHidden {
            hideCursor()
            isRemoteCursorHidden = true
        } else if !hide && isRemoteCursorHidden {
            unhideCursor()
            isRemoteCursorHidden = false
        }
    }

    private func applyCurrentCursor() {
        guard isPointerInside, isInputActive, !isViewHidden, !isRelativeMouseMode else {
            setRemoteCursorHidden(false)
            return
        }
        if currentShape == .hidden {
            setRemoteCursorHidden(true)
            return
        }
        setRemoteCursorHidden(false)
        if let cursor = Self.nsCursor(for: currentShape) {
            setCursor(cursor)
        }
    }
}
#endif

// MARK: - Letterbox & Zoom-Aware Coordinate Mapper

/// Aspect-fit letterbox and zoom-aware coordinate mapper shared by macOS and iOS desktop canvases.
/// - When `clamp == false` (hover / mouseDown), points falling in black letterbox bars return `nil`.
/// - When `clamp == true` (active drag / wheel), coordinates clamp cleanly to `[0, 1]`.
/// - `viewportToNormalized` and `normalizedToViewport` are exact inverses under `DesktopViewportState`
///   so virtual cursors and tap ripples stay locked to the remote pixel when zoomed.
public enum DesktopLetterboxCoordinateMapper: Sendable {
    public static func fittedVideoRect(in containerSize: CGSize, aspect: CGFloat) -> CGRect {
        DesktopViewportState.aspectFitRect(containerSize: containerSize, aspect: aspect)
    }

    public static func normalizedPoint(
        from viewPoint: CGPoint,
        in containerSize: CGSize,
        remoteAspect: CGFloat,
        clamp: Bool
    ) -> CGPoint? {
        let videoRect = fittedVideoRect(in: containerSize, aspect: remoteAspect)
        return normalizedPoint(from: viewPoint, fittedVideoRect: videoRect, clamp: clamp)
    }

    public static func normalizedPoint(
        from viewPoint: CGPoint,
        fittedVideoRect videoRect: CGRect,
        clamp: Bool
    ) -> CGPoint? {
        guard videoRect.width > 1, videoRect.height > 1 else { return nil }
        let nx = (viewPoint.x - videoRect.minX) / videoRect.width
        let ny = (viewPoint.y - videoRect.minY) / videoRect.height
        if !clamp {
            guard nx >= 0.0, nx <= 1.0, ny >= 0.0, ny <= 1.0 else {
                return nil
            }
            return CGPoint(x: nx, y: ny)
        }
        return CGPoint(
            x: min(max(nx, 0.0), 1.0),
            y: min(max(ny, 0.0), 1.0)
        )
    }

    /// Maps a point in the container/viewport coordinate space to normalized `[0, 1]` remote coordinates,
    /// accounting for `DesktopViewportState` zoom scale, pan offset, and aspect-fit letterboxing.
    public static func viewportToNormalized(
        point: CGPoint,
        containerSize: CGSize,
        remoteAspect: CGFloat,
        viewport: DesktopViewportState,
        clamp: Bool = false
    ) -> CGPoint? {
        let fitRect = fittedVideoRect(in: containerSize, aspect: remoteAspect)
        guard fitRect.width > 1, fitRect.height > 1 else { return nil }

        let center = CGPoint(x: containerSize.width / 2.0, y: containerSize.height / 2.0)
        let scale = max(viewport.scale, 0.001)
        let unscaledX = (point.x - center.x - viewport.offset.width) / scale + center.x
        let unscaledY = (point.y - center.y - viewport.offset.height) / scale + center.y

        return normalizedPoint(
            from: CGPoint(x: unscaledX, y: unscaledY),
            fittedVideoRect: fitRect,
            clamp: clamp
        )
    }

    /// Inverse of `viewportToNormalized`: maps normalized `[0, 1]` remote coordinates back to
    /// container/viewport coordinates for virtual cursor and tap ripple overlays.
    public static func normalizedToViewport(
        normalizedPoint: CGPoint,
        containerSize: CGSize,
        remoteAspect: CGFloat,
        viewport: DesktopViewportState
    ) -> CGPoint {
        let fitRect = fittedVideoRect(in: containerSize, aspect: remoteAspect)
        let unscaledX = fitRect.minX + normalizedPoint.x * fitRect.width
        let unscaledY = fitRect.minY + normalizedPoint.y * fitRect.height
        let center = CGPoint(x: containerSize.width / 2.0, y: containerSize.height / 2.0)
        return CGPoint(
            x: (unscaledX - center.x) * viewport.scale + center.x + viewport.offset.width,
            y: (unscaledY - center.y) * viewport.scale + center.y + viewport.offset.height
        )
    }
}

// MARK: - Anchored 1x-6x Pinch Zoom & Pan Clamping Helper

/// Functional helper wrapping `DesktopViewportState` for anchored 1x–6x pinch zoom and pan clamping.
public enum DesktopAnchoredZoomHelper: Sendable {
    public static let minScale: CGFloat = DesktopViewportState.minScale
    public static let maxScale: CGFloat = DesktopViewportState.maxScale

    public static func clampedScale(_ rawScale: CGFloat) -> CGFloat {
        DesktopViewportState.clampScale(rawScale)
    }

    public static func clampedOffset(
        _ proposed: CGSize,
        scale: CGFloat,
        containerSize: CGSize,
        remoteAspect: CGFloat,
        bottomInset: CGFloat = 0
    ) -> CGSize {
        let fitRect = DesktopLetterboxCoordinateMapper.fittedVideoRect(
            in: containerSize,
            aspect: remoteAspect
        )
        return DesktopViewportState.clampedOffset(
            proposed,
            scale: clampedScale(scale),
            contentSize: fitRect.size,
            containerSize: containerSize,
            bottomInset: bottomInset
        )
    }

    public static func zoomed(
        state: DesktopViewportState,
        toScale rawScale: CGFloat,
        anchor: CGPoint,
        containerSize: CGSize,
        remoteAspect: CGFloat,
        bottomInset: CGFloat = 0
    ) -> DesktopViewportState {
        let fitRect = DesktopLetterboxCoordinateMapper.fittedVideoRect(
            in: containerSize,
            aspect: remoteAspect
        )
        var next = state
        next.applyZoom(
            newScale: rawScale,
            anchorInContainer: anchor,
            containerSize: containerSize,
            contentRect: fitRect,
            bottomInset: bottomInset
        )
        return next
    }

    public static func zoomedByFactor(
        state: DesktopViewportState,
        factor: CGFloat,
        anchor: CGPoint,
        containerSize: CGSize,
        remoteAspect: CGFloat,
        bottomInset: CGFloat = 0
    ) -> DesktopViewportState {
        zoomed(
            state: state,
            toScale: state.scale * factor,
            anchor: anchor,
            containerSize: containerSize,
            remoteAspect: remoteAspect,
            bottomInset: bottomInset
        )
    }

    public static func panned(
        state: DesktopViewportState,
        by delta: CGSize,
        containerSize: CGSize,
        remoteAspect: CGFloat,
        bottomInset: CGFloat = 0
    ) -> DesktopViewportState {
        let fitRect = DesktopLetterboxCoordinateMapper.fittedVideoRect(
            in: containerSize,
            aspect: remoteAspect
        )
        var next = state
        next.applyPan(delta: delta, contentSize: fitRect.size, containerSize: containerSize, bottomInset: bottomInset)
        return next
    }

    /// Auto-pans a zoomed viewport when a screen-space cursor approaches the container edge,
    /// matching Pebble's `DesktopViewportState.ensuringVisible`.
    public static func ensuringVisible(
        state: DesktopViewportState,
        screenPoint: CGPoint,
        containerSize: CGSize,
        remoteAspect: CGFloat,
        margin: CGFloat? = nil
    ) -> DesktopViewportState {
        guard state.isZoomed, containerSize.width > 0, containerSize.height > 0 else { return state }
        let pad = margin ?? min(48, min(containerSize.width, containerSize.height) * 0.12)
        var dx: CGFloat = 0
        var dy: CGFloat = 0
        if screenPoint.x < pad {
            dx = pad - screenPoint.x
        } else if screenPoint.x > containerSize.width - pad {
            dx = (containerSize.width - pad) - screenPoint.x
        }
        if screenPoint.y < pad {
            dy = pad - screenPoint.y
        } else if screenPoint.y > containerSize.height - pad {
            dy = (containerSize.height - pad) - screenPoint.y
        }
        guard dx != 0 || dy != 0 else { return state }
        return panned(state: state, by: CGSize(width: dx, height: dy), containerSize: containerSize, remoteAspect: remoteAspect)
    }
}
